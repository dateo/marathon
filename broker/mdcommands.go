package main

// Agents ask for commands to run ("please run and paste the output: for p in
// …; do …; done") without putting them in a ``` fence. As Markdown such a
// line is a paragraph: proportional type, wrapped anywhere, no Copy button.
// fenceCommands puts unfenced lines that are plainly shell commands into a
// ```sh fence, so the inbox shows them as code to copy.

import (
	"regexp"
	"strings"
)

// shellStart: a line that begins like a command (an optional "$ " prompt,
// then a shell keyword or a command line tool).
var shellStart = regexp.MustCompile(`^(\$ +)?(for|while|until|if|case|export|source|sudo|env|cd|ls|cat|echo|printf|grep|rg|sed|awk|find|xargs|cp|mv|rm|mkdir|chmod|chown|tar|unzip|` +
	`curl|wget|jq|yq|ssh|scp|rsync|git|gh|glab|make|go|npm|npx|node|python3?|pip3?|uv|bash|sh|` +
	`kubectl|helm|flux|kustomize|kubeseal|argocd|clusterctl|talosctl|bao|vault|terraform|tofu|aws|az|gcloud|openstack|` +
	`docker|podman|systemctl|journalctl|virsh|qemu-img|ip|nft|iptables|openssl|base64|psql|mysql|redis-cli|apt|apt-get|dnf|yum|brew|stackctl) `)

// shellSyntax: what prose seldom has and a command line usually does: a
// pipe, a separator, a variable, a redirection or an option.
var shellSyntax = regexp.MustCompile(`[|;$<>]|&&|(^|\s)--?[A-Za-z]`)

// shellLine: whether line (outside a fence) is a command to copy.
func shellLine(line string) bool {
	t := strings.TrimSpace(line)
	if t == "" || strings.Contains(t, "`") || strings.HasSuffix(t, ":") || line != strings.TrimLeft(line, " \t") && !strings.HasPrefix(t, "$ ") {
		return false
	}
	return shellStart.MatchString(t) && (strings.HasPrefix(t, "$ ") || strings.HasSuffix(t, "\\") || shellSyntax.MatchString(t))
}

var mdFence = regexp.MustCompile("^\\s*(```|~~~)")

// fenceCommands: md with its unfenced command lines in ```sh fences. A run of
// command lines, and the lines a trailing backslash continues, is one fence.
func fenceCommands(md string) string {
	lines := strings.Split(md, "\n")
	out := make([]string, 0, len(lines)+4)
	inFence, changed := "", false
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if m := mdFence.FindStringSubmatch(l); m != nil {
			switch {
			case inFence == "":
				inFence = m[1]
			case m[1] == inFence:
				inFence = ""
			}
		}
		if inFence != "" || !shellLine(l) {
			out = append(out, l)
			continue
		}
		out = append(out, "```sh")
		for ; i < len(lines); i++ {
			cmd := lines[i] // a continuation keeps its indent; a prompt goes
			if t := strings.TrimSpace(cmd); strings.HasPrefix(t, "$ ") {
				cmd = strings.TrimPrefix(t, "$ ")
			}
			out = append(out, cmd)
			cont := strings.HasSuffix(strings.TrimSpace(lines[i]), "\\")
			if i+1 >= len(lines) || !(cont || shellLine(lines[i+1])) {
				break
			}
		}
		out = append(out, "```")
		changed = true
	}
	if !changed {
		return md
	}
	return strings.Join(out, "\n")
}
