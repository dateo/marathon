package main

import (
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Error pages of the UI listener, in the dateo style (web/errors/error.css with
// the dateo tokens): what happened, what it means, what to do. Browsers get the
// page; API clients (stackctl, the host worker, fetch) get {"error": …}.

type errorFact struct{ K, V string }

type errorPage struct {
	Code             int
	Name, Icon, Tone string // Icon: "lock" | "search" | "alert"; Tone: "danger" | "warning" | ""
	Title, What      string
	Todo             string
	Facts            []errorFact
	Link, LinkText   string
}

// Lucide icons (ISC licence), stroke 2, currentColor: lock, search, circle-alert.
var errorIcons = map[string]template.HTML{
	"lock":   `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect width="18" height="11" x="3" y="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/></svg>`,
	"search": `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/></svg>`,
	"alert":  `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="10"/><line x1="12" x2="12" y1="8" y2="12"/><line x1="12" x2="12.01" y1="16" y2="16"/></svg>`,
}

var errorTmpl = template.Must(template.New("error").Funcs(template.FuncMap{
	"icon": func(name string) template.HTML { return errorIcons[name] },
}).Parse(`<!doctype html>
<html lang="en" data-theme="light">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="referrer" content="no-referrer">
<meta name="robots" content="noindex">
<link rel="icon" href="/brand/favicon.svg" type="image/svg+xml">
<link rel="icon" href="/brand/favicon-32.png" sizes="32x32" type="image/png">
<title>{{.Title}} · marathon</title>
<script src="/errors/theme.js"></script>
<link rel="stylesheet" href="/vendor/dateo/tokens.css">
<link rel="stylesheet" href="/errors/error.css">
</head>
<body>
<header class="bar"><img class="brand" src="/brand/marathon-wordmark-dark.svg" alt="marathon" width="119" height="22"></header>
<main id="main">
<section class="card" aria-labelledby="title">
<div class="icon {{.Tone}}">{{icon .Icon}}</div>
<p class="code">{{.Code}} · {{.Name}}</p>
<h1 id="title">{{.Title}}</h1>
<p class="muted">{{.What}}</p>
{{if .Todo}}<h2>What to do</h2><p>{{.Todo}}</p>{{end}}
{{if .Facts}}<dl>{{range .Facts}}<dt>{{.K}}</dt><dd>{{.V}}</dd>{{end}}</dl>{{end}}
{{if .Link}}<div class="actions"><a class="btn" href="{{.Link}}">{{.LinkText}}</a></div>{{end}}
</section>
</main>
</body>
</html>
`))

// wantsHTML: a browser navigating, not an API client.
func wantsHTML(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/html") && !strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasPrefix(r.URL.Path, "/host/")
}

func writeError(w http.ResponseWriter, r *http.Request, p errorPage) {
	setSecurityHeaders(w)
	w.Header().Set("Cache-Control", "no-store")
	if !wantsHTML(r) {
		msg := p.Title + ". " + p.What
		if p.Todo != "" {
			msg += " " + p.Todo
		}
		fail(w, p.Code, msg)
		return
	}
	if p.Name == "" {
		p.Name = http.StatusText(p.Code)
	}
	p.Facts = append(p.Facts, errorFact{"Time", time.Now().Format("2006-01-02 15:04:05 MST")})
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(p.Code)
	_ = errorTmpl.Execute(w, p)
}

func notAllowedPage(addr string) errorPage {
	return errorPage{Code: http.StatusForbidden, Name: "Not allowed", Icon: "lock", Tone: "danger",
		Title: "This device may not use the stack inbox",
		What: "The inbox only accepts connections from the addresses its owner allowed, and yours is not one of them. " +
			"Nothing was shown or changed.",
		Todo: "If this is your device, add its address in stackctl on the stack's machine: Setup, Configuration, " +
			"Web inbox access, Allowed clients. If you are on the VPN, check that this device sends its traffic through it.",
		Facts: []errorFact{{"Your address", addr}}}
}

func notFoundPage(path string) errorPage {
	return errorPage{Code: http.StatusNotFound, Name: "Not found", Icon: "search",
		Title: "This page does not exist",
		What:  "The web inbox has no page at " + path + ". The link may be old or mistyped.",
		Link:  "/", LinkText: "Open the inbox"}
}

// publicAsset is what a refused client may still load: the error page's own
// stylesheet, script, the design tokens and fonts, and the logo and favicon.
// Nothing else.
func publicAsset(r *http.Request) bool {
	return r.Method == http.MethodGet && (strings.HasPrefix(r.URL.Path, "/errors/") ||
		strings.HasPrefix(r.URL.Path, "/vendor/dateo/") || strings.HasPrefix(r.URL.Path, "/brand/"))
}

// portSignInPage is what a browser sees on a forwarded agent port before it
// signed in to the web UI.
func portSignInPage(uiURL string) errorPage {
	return errorPage{Code: http.StatusUnauthorized, Name: "Sign in first", Icon: "lock", Tone: "warning",
		Title: "Sign in to the web UI first",
		What:  "This port belongs to an agent's app. It opens only for someone who is signed in to the web UI on this machine.",
		Todo:  "Sign in to the web UI, then reload this page.",
		Link:  uiURL, LinkText: "Open the web UI"}
}

// portDownPage is the answer when the agent's app does not answer.
func portDownPage(f portForward) errorPage {
	addr := f.Agent + ":" + strconv.Itoa(f.Port)
	return errorPage{Code: http.StatusBadGateway, Name: "Nothing listening", Icon: "alert", Tone: "warning",
		Title: "Nothing answers on this port",
		What:  "The broker could not reach " + addr + ". The app may not run yet, or it listens only on the agent's own loopback.",
		Todo:  "Start the app in the agent and let it listen on 0.0.0.0, not on 127.0.0.1 or localhost.",
		Facts: []errorFact{{"Agent port", addr}}}
}
