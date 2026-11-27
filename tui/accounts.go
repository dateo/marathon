package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed usage.py
var usageScript string

type Limit struct {
	Utilization float64 `json:"utilization"`
	ResetsAt    string  `json:"resets_at"`
}

type TokenWindow struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheWrite int64 `json:"cacheWrite"`
	CacheRead  int64 `json:"cacheRead"`
	Messages   int64 `json:"messages"`
}

// In counts everything the model read: fresh input plus cache writes/reads.
func (w TokenWindow) In() int64 { return w.Input + w.CacheWrite + w.CacheRead }

type Account struct {
	Service string
	Running bool
	Err     string

	Identity struct {
		Label        string `json:"label"`
		Email        string `json:"email"`
		Organization string `json:"organization"`
		Color        string `json:"color"`
	} `json:"identity"`
	Auth struct {
		LoggedIn         bool   `json:"loggedIn"`
		AuthMethod       string `json:"authMethod"`
		Email            string `json:"email"`
		OrgName          string `json:"orgName"`
		SubscriptionType string `json:"subscriptionType"`
		LoginExpiresAt   any    `json:"loginExpiresAt"`
		Error            string `json:"error"`
	} `json:"auth"`
	Plan struct {
		SubscriptionType string `json:"subscriptionType"`
		RateLimitTier    string `json:"rateLimitTier"`
	} `json:"plan"`
	Limits map[string]json.RawMessage `json:"limits"`
	Usage  struct {
		Windows      map[string]TokenWindow `json:"windows"`
		Models7d     map[string]int64       `json:"models7d"`
		Sessions7d   int                    `json:"sessions7d"`
		LastActivity int64                  `json:"lastActivity"`
	} `json:"usage"`
}

// LimitList returns plan limits sorted with the 5h window first.
func (a Account) LimitList() (names []string, limits []Limit, errMsg string) {
	for k, raw := range a.Limits {
		if k == "error" {
			_ = json.Unmarshal(raw, &errMsg)
			continue
		}
		var l Limit
		if json.Unmarshal(raw, &l) == nil {
			names = append(names, k)
			limits = append(limits, l)
		}
	}
	idx := make([]int, len(names))
	for i := range idx {
		idx[i] = i
	}
	rank := func(n string) string {
		if n == "five_hour" {
			return "0"
		}
		if n == "seven_day" {
			return "1"
		}
		return "2" + n
	}
	sort.Slice(idx, func(i, j int) bool { return rank(names[idx[i]]) < rank(names[idx[j]]) })
	sn, sl := make([]string, len(idx)), make([]Limit, len(idx))
	for i, k := range idx {
		sn[i], sl[i] = names[k], limits[k]
	}
	return sn, sl, errMsg
}

func (s *Stack) Accounts(ctx context.Context, snap Snapshot, withLimits bool) []Account {
	var agents []ServiceStatus
	for _, st := range snap.Services {
		if st.Agent && !st.Orphan {
			agents = append(agents, st)
		}
	}
	out := make([]Account, len(agents))
	var wg sync.WaitGroup
	for i, st := range agents {
		out[i] = Account{Service: st.Name, Running: st.Running()}
		if !st.Running() {
			continue
		}
		wg.Add(1)
		go func(i int, name string) {
			defer wg.Done()
			args := []string{"compose", "exec", "-T", name, "python3", "-"}
			if withLimits {
				args = append(args, "--limits")
			}
			cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
			defer cancel()
			c := s.cmd(cctx, "docker", args...)
			c.Stdin = strings.NewReader(usageScript)
			var stderr strings.Builder
			c.Stderr = &stderr
			raw, err := c.Output()
			acc := Account{Service: name, Running: true}
			if err != nil {
				acc.Err = lastLine(stderr.String())
				if acc.Err == "" {
					acc.Err = err.Error()
				}
			} else if err := json.Unmarshal(raw, &acc); err != nil {
				acc.Err = fmt.Sprintf("bad output: %v", err)
			}
			acc.Service, acc.Running = name, true
			out[i] = acc
		}(i, st.Name)
	}
	wg.Wait()
	return out
}
