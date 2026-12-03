// docker-gate stands between the agents and the Docker-in-Docker daemon:
// it forwards harmless Docker API calls, refuses the ones that would reach
// past dind, and asks the user, through the session broker, before a pull,
// a build or a container start.
package main

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// config is the gate's environment.
type config struct {
	Listen     string
	LiveListen string
	DindURL    string
	CertPath   string
	BrokerURL  string
	Token      string
	Wait       time.Duration
	Roots      []string
	User       string
}

// loadConfig reads the environment through getenv and refuses settings that
// would open the gate: no broker token, or a bind root that is "/", empty or
// relative.
func loadConfig(getenv func(string) string) (config, error) {
	get := func(key, def string) string {
		if v := getenv(key); v != "" {
			return v
		}
		return def
	}
	c := config{
		Listen:     get("DOCKER_GATE_LISTEN", ":2375"),
		LiveListen: get("DOCKER_GATE_LIVE_LISTEN", ":2380"),
		DindURL:    get("DIND_URL", "https://dind:2376"),
		CertPath:   get("DOCKER_CERT_PATH", "/certs/client"),
		BrokerURL:  get("BROKER_URL", "http://session-broker:8790"),
		Token:      getenv("DOCKER_GATE_TOKEN"),
		User:       getenv("DOCKER_GATE_USER"),
	}
	if c.Token == "" {
		return c, errors.New("DOCKER_GATE_TOKEN is not set")
	}
	secs, err := strconv.Atoi(get("DOCKER_GATE_WAIT", "600"))
	if err != nil || secs <= 0 {
		return c, fmt.Errorf("DOCKER_GATE_WAIT must be a positive number of seconds, not %q", getenv("DOCKER_GATE_WAIT"))
	}
	c.Wait = time.Duration(secs) * time.Second
	if roots := getenv("DOCKER_BIND_ROOTS"); roots != "" {
		for _, root := range strings.Split(roots, ":") {
			if !path.IsAbs(root) || path.Clean(root) == "/" {
				return c, fmt.Errorf("DOCKER_BIND_ROOTS entry %q must be an absolute path other than /", root)
			}
			c.Roots = append(c.Roots, path.Clean(root))
		}
	}
	return c, nil
}

// upstreamTransport talks to dind; https needs the client certificate from
// certPath (ca.pem, cert.pem, key.pem).
func upstreamTransport(u *url.URL, certPath string) (*http.Transport, error) {
	t := http.DefaultTransport.(*http.Transport).Clone()
	// dind is dialled directly: a proxy from the environment must not
	// receive the agents' requests, and the hijacked connections of attach,
	// exec and BuildKit need HTTP/1.1.
	t.Proxy = nil
	t.ForceAttemptHTTP2 = false
	if u.Scheme != "https" {
		return t, nil
	}
	ca, err := os.ReadFile(filepath.Join(certPath, "ca.pem"))
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, fmt.Errorf("no certificate in %s", filepath.Join(certPath, "ca.pem"))
	}
	cert, err := tls.LoadX509KeyPair(filepath.Join(certPath, "cert.pem"), filepath.Join(certPath, "key.pem"))
	if err != nil {
		return nil, err
	}
	t.TLSClientConfig = &tls.Config{RootCAs: pool, Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	return t, nil
}

func main() {
	health := flag.Bool("health", false, "check that the gate listens and exit (for the container healthcheck)")
	flag.Parse()
	if *health {
		// A dial, not a request: the gate refuses every caller that is not
		// an agent, the healthcheck included.
		listen := os.Getenv("DOCKER_GATE_LISTEN")
		if listen == "" {
			listen = ":2375"
		}
		conn, err := net.DialTimeout("tcp", "127.0.0.1"+listen[strings.LastIndex(listen, ":"):], 2*time.Second)
		if err != nil {
			os.Exit(1)
		}
		conn.Close()
		os.Exit(0)
	}

	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		log.Fatalf("docker-gate: %v", err)
	}
	upstream, err := url.Parse(cfg.DindURL)
	if err != nil || upstream.Host == "" {
		log.Fatalf("docker-gate: DIND_URL %q is not a URL", cfg.DindURL)
	}
	transport, err := upstreamTransport(upstream, cfg.CertPath)
	if err != nil {
		log.Fatalf("docker-gate: TLS for %s: %v", cfg.DindURL, err)
	}
	if len(cfg.Roots) == 0 {
		log.Print("DOCKER_BIND_ROOTS is empty: no bind mounts are allowed")
	}
	g := &Gate{
		Upstream:  upstream,
		Transport: transport,
		Asker:     brokerAsker{URL: cfg.BrokerURL, Token: cfg.Token, Client: &http.Client{}},
		Policy:    Policy{Roots: cfg.Roots, User: cfg.User},
		Wait:      cfg.Wait,
		Lookup:    net.DefaultResolver.LookupAddr,
	}
	// The live view for the broker (mcp-net), with the gate's token.
	live := &http.Server{Addr: cfg.LiveListen, Handler: g.LiveHandler(cfg.Token), ReadHeaderTimeout: 10 * time.Second}
	go func() { log.Fatal(live.ListenAndServe()) }()
	srv := &http.Server{Addr: cfg.Listen, Handler: g, ReadHeaderTimeout: 30 * time.Second}
	log.Printf("docker-gate listening on %s, forwarding to %s", cfg.Listen, cfg.DindURL)
	log.Fatal(srv.ListenAndServe())
}
