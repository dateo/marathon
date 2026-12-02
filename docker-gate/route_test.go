package main

import "testing"

func TestClassify(t *testing.T) {
	tests := []struct {
		method, path string
		want         Route
	}{
		// Everything read-only passes.
		{"GET", "/containers/json", Route{Verdict: Pass, Kind: "other"}},
		{"HEAD", "/_ping", Route{Verdict: Pass, Kind: "other"}},
		{"GET", "/images/create", Route{Verdict: Pass, Kind: "other"}},
		{"POST", "/_ping", Route{Verdict: Pass, Kind: "other"}},
		{"POST", "/containers/x/stop", Route{Verdict: Pass, Kind: "other", Ref: "x"}},
		{"POST", "/containers/x/kill", Route{Verdict: Pass, Kind: "other", Ref: "x"}},
		{"POST", "/containers/x/restart", Route{Verdict: Pass, Kind: "other", Ref: "x"}},
		{"POST", "/containers/x/wait", Route{Verdict: Pass, Kind: "other", Ref: "x"}},
		{"POST", "/containers/x/attach", Route{Verdict: Pass, Kind: "other", Ref: "x"}},
		{"POST", "/containers/x/resize", Route{Verdict: Pass, Kind: "other", Ref: "x"}},
		{"POST", "/containers/x/pause", Route{Verdict: Pass, Kind: "other", Ref: "x"}},
		{"POST", "/containers/x/unpause", Route{Verdict: Pass, Kind: "other", Ref: "x"}},
		{"POST", "/containers/x/rename", Route{Verdict: Pass, Kind: "other", Ref: "x"}},
		{"DELETE", "/containers/x", Route{Verdict: Pass, Kind: "other", Ref: "x"}},
		{"DELETE", "/images/x", Route{Verdict: Pass, Kind: "other"}},
		{"DELETE", "/networks/x", Route{Verdict: Pass, Kind: "other"}},
		{"DELETE", "/volumes/x", Route{Verdict: Pass, Kind: "other"}},
		{"POST", "/networks/create", Route{Verdict: Pass, Kind: "other"}},
		{"POST", "/networks/x/connect", Route{Verdict: Pass, Kind: "other"}},
		{"POST", "/networks/x/disconnect", Route{Verdict: Pass, Kind: "other"}},
		{"POST", "/volumes/create", Route{Verdict: Pass, Kind: "other"}},
		{"POST", "/images/x/tag", Route{Verdict: Pass, Kind: "other"}},
		{"DELETE", "/images/myorg/app", Route{Verdict: Pass, Kind: "other"}},
		{"POST", "/images/ghcr.io/x/y:1/tag", Route{Verdict: Pass, Kind: "other"}},
		{"POST", "/containers/prune", Route{Verdict: Pass, Kind: "other"}},
		{"POST", "/images/prune", Route{Verdict: Pass, Kind: "other"}},
		{"POST", "/volumes/prune", Route{Verdict: Pass, Kind: "other"}},
		{"POST", "/networks/prune", Route{Verdict: Pass, Kind: "other"}},
		{"POST", "/build/prune", Route{Verdict: Pass, Kind: "other"}},
		{"POST", "/exec/x/start", Route{Verdict: Pass, Kind: "other"}},
		{"POST", "/exec/x/resize", Route{Verdict: Pass, Kind: "other"}},
		{"POST", "/session", Route{Verdict: Pass, Kind: "other"}},

		// Things that run or import code ask the user.
		{"POST", "/images/create", Route{Verdict: Ask, Kind: "pull"}},
		{"POST", "/images/load", Route{Verdict: Ask, Kind: "load"}},
		{"POST", "/build", Route{Verdict: Ask, Kind: "build"}},
		{"POST", "/grpc", Route{Verdict: Ask, Kind: "buildkit"}},
		{"POST", "/containers/create", Route{Verdict: Ask, Kind: "create"}},
		{"POST", "/containers/x/start", Route{Verdict: Ask, Kind: "start", Ref: "x"}},
		{"POST", "/containers/x/exec", Route{Verdict: Ask, Kind: "exec", Ref: "x"}},
		{"PUT", "/containers/x/archive", Route{Verdict: Ask, Kind: "archive", Ref: "x"}},

		// Everything else is refused.
		{"POST", "/containers/x/update", Route{Verdict: Refuse, Kind: "other", Ref: "x"}},
		{"POST", "/plugins/pull", Route{Verdict: Refuse, Kind: "other"}},
		{"POST", "/swarm/init", Route{Verdict: Refuse, Kind: "other"}},
		{"POST", "/secrets/create", Route{Verdict: Refuse, Kind: "other"}},
		{"POST", "/configs/create", Route{Verdict: Refuse, Kind: "other"}},
		{"POST", "/services/create", Route{Verdict: Refuse, Kind: "other"}},
		{"POST", "/images/x/push", Route{Verdict: Refuse, Kind: "other"}},
		{"POST", "/images/myorg/app/push", Route{Verdict: Refuse, Kind: "other"}},
		{"POST", "/images/a/b/push", Route{Verdict: Refuse, Kind: "other"}},
		{"POST", "/auth", Route{Verdict: Refuse, Kind: "other"}},
		{"POST", "/commit", Route{Verdict: Refuse, Kind: "other"}},
		{"PATCH", "/anything", Route{Verdict: Refuse, Kind: "other"}},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			if got := classify(tt.method, tt.path); got != tt.want {
				t.Errorf("classify(%s, %s) = %+v, want %+v", tt.method, tt.path, got, tt.want)
			}
		})
	}
}

func TestClassifyStripsAPIVersion(t *testing.T) {
	a := classify("POST", "/v1.47/containers/create")
	b := classify("POST", "/containers/create")
	if a != b || a.Kind != "create" {
		t.Errorf("versioned %+v differs from unversioned %+v", a, b)
	}
}
