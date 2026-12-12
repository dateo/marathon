package main

import (
	"net/http"
	"regexp"
	"strings"
)

// Verdict is what the gate does with a request before any policy is applied.
type Verdict int

const (
	// Pass forwards the request without asking anyone.
	Pass Verdict = iota
	// Ask forwards the request only after the user approved it.
	Ask
	// Refuse answers the request with an error and never reaches the daemon.
	Refuse
)

// Route is the classification of one Docker Engine API request. Kind names
// the operation for the approval prompt and the policy; Ref is the container
// reference taken from the path, empty when the path has none. ID is the
// full ID of that container once the gate checked that it belongs to the
// calling agent; the request then goes to the ID, and Ref is only shown.
type Route struct {
	Verdict Verdict
	Kind    string
	Ref     string
	ID      string
}

// apiVersion matches the optional /v1.47 prefix clients put in front of every
// path. It is stripped so that versioned and unversioned requests classify
// identically.
var apiVersion = regexp.MustCompile(`^/v\d+\.\d+`)

// passContainerActions are the container operations that only act on a
// container which already exists and so cannot introduce new code.
// restart starts the container again, so the gate checks it like a start
// (Gate.restart) before it passes.
var passContainerActions = map[string]bool{
	"stop": true, "kill": true, "restart": true, "wait": true, "attach": true,
	"resize": true, "pause": true, "unpause": true, "rename": true,
}

// askContainerActions are the container operations that run or change code
// inside a container, mapped to the Kind shown to the user.
var askContainerActions = map[string]string{
	"start": "start",
	"exec":  "exec",
}

// classify decides what to do with a request. The path must not carry a
// query string. Anything not listed explicitly is refused, so a new Docker
// API endpoint is closed until someone decides about it.
func classify(method, path string) Route {
	path = apiVersion.ReplaceAllString(path, "")
	segs := strings.Split(strings.Trim(path, "/"), "/")

	route := Route{Verdict: Refuse, Kind: "other"}
	if segs[0] == "containers" && len(segs) >= 2 {
		switch segs[1] {
		case "create", "prune", "json":
		default:
			route.Ref = segs[1]
		}
	}

	if method == http.MethodGet || method == http.MethodHead {
		route.Verdict = Pass
		return route
	}

	switch method {
	case http.MethodPost:
		switch {
		case path == "/_ping", path == "/session":
			route.Verdict = Pass
		case path == "/images/create":
			return Route{Verdict: Ask, Kind: "pull"}
		case path == "/images/load":
			return Route{Verdict: Ask, Kind: "load"}
		case path == "/build":
			return Route{Verdict: Ask, Kind: "build"}
		case path == "/grpc":
			return Route{Verdict: Ask, Kind: "buildkit"}
		case path == "/containers/create":
			return Route{Verdict: Ask, Kind: "create"}
		case len(segs) == 2 && segs[1] == "prune" && isPrunable(segs[0]):
			route.Verdict = Pass
		case len(segs) == 3 && segs[0] == "containers":
			if kind, ok := askContainerActions[segs[2]]; ok {
				route.Verdict, route.Kind = Ask, kind
			} else if passContainerActions[segs[2]] {
				route.Verdict = Pass
			}
		case path == "/networks/create", path == "/volumes/create":
			route.Verdict = Pass
		case len(segs) == 3 && segs[0] == "networks" && (segs[2] == "connect" || segs[2] == "disconnect"):
			route.Verdict = Pass
		case len(segs) >= 3 && segs[0] == "images" && segs[len(segs)-1] == "tag":
			// A tag can give an agent's own image the name of one the user
			// knows (alpine), which a later create prompt then shows.
			return Route{Verdict: Ask, Kind: "tag"}
		case len(segs) == 3 && segs[0] == "exec" && (segs[2] == "start" || segs[2] == "resize"):
			route.Verdict = Pass
		}
	case http.MethodPut:
		if len(segs) == 3 && segs[0] == "containers" && segs[2] == "archive" {
			route.Verdict, route.Kind = Ask, "archive"
		}
	case http.MethodDelete:
		// Image names may contain slashes (myorg/app, ghcr.io/x/y:1) and the
		// Docker client does not escape them, so images take any depth.
		if len(segs) >= 2 && segs[0] == "images" ||
			len(segs) == 2 && (segs[0] == "containers" || segs[0] == "networks" || segs[0] == "volumes") {
			route.Verdict = Pass
		}
	}
	return route
}

// isPrunable reports whether the first path segment is a resource type that
// the Docker API can prune.
func isPrunable(resource string) bool {
	switch resource {
	case "containers", "images", "volumes", "networks", "build":
		return true
	}
	return false
}
