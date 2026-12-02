package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
)

// oddRequest returns why a request is refused before it is classified, or
// "". The gate and the daemon must read the same path and the same options:
// a percent-encoded path or a ".." segment could be read one way here and
// another way there, and a form body overrides the URL query for the
// daemon's r.FormValue, where the gate's checks read the query.
func oddRequest(r *http.Request) string {
	if r.URL.RawPath != "" {
		return "percent-encoded paths are not allowed"
	}
	p := r.URL.Path
	if !strings.HasPrefix(p, "/") {
		return "the path must start with /"
	}
	for _, seg := range strings.Split(p[1:], "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Sprintf("path %s has an empty, . or .. segment", shown(p))
		}
	}
	types := r.Header.Values("Content-Type")
	if len(types) > 1 {
		return "more than one Content-Type"
	}
	if len(types) == 1 && isForm(types[0]) {
		return "form bodies are not allowed"
	}
	return ""
}

// isForm reports whether a Content-Type makes Go's ParseForm or
// ParseMultipartForm read the body. Both the parsed media type and the raw
// text before ";" are checked, so a header the parser rejects is judged too.
func isForm(contentType string) bool {
	raw, _, _ := strings.Cut(contentType, ";")
	types := []string{strings.ToLower(strings.TrimSpace(raw))}
	if media, _, err := mime.ParseMediaType(contentType); err == nil || media != "" {
		types = append(types, media)
	}
	for _, t := range types {
		if t == "application/x-www-form-urlencoded" || strings.HasPrefix(t, "multipart/") {
			return true
		}
	}
	return false
}

// apiPath is the request path without the /v1.xx prefix.
func apiPath(r *http.Request) string {
	return apiVersion.ReplaceAllString(r.URL.Path, "")
}

// containerAction returns "start" for /containers/{ref}/start and the like,
// or "" for other paths.
func containerAction(r *http.Request) string {
	segs := strings.Split(strings.TrimPrefix(apiPath(r), "/"), "/")
	if len(segs) == 3 && segs[0] == "containers" {
		return segs[2]
	}
	return ""
}

// readBody reads a JSON request body of at most maxBody bytes.
func readBody(r *http.Request) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		return nil, fmt.Errorf("reading the body: %v", err)
	}
	if len(b) > maxBody {
		return nil, errors.New("the body is too large")
	}
	return b, nil
}

// setBody replaces the request body with b, with a matching length.
func setBody(r *http.Request, b []byte) {
	r.Body = io.NopCloser(bytes.NewReader(b))
	if len(b) == 0 {
		r.Body = http.NoBody
	}
	r.ContentLength = int64(len(b))
	r.TransferEncoding = nil
}
