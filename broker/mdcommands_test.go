package main

import "testing"

// TestFenceCommands: an ask's unfenced commands become code to copy; prose,
// lists, inline code and existing fences stay as they are.
func TestFenceCommands(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"the ask from the inbox",
			"Logged in with bao as platform-admin, please run and paste the output:\n\n" +
				"for p in a/b c/d; do printf '%s: ' $p; bao kv get -mount=kv -format=json $p | jq -c '.data.data|keys'; done\n\n" +
				"And on -mgmt, the same for the Secrets today:\n" +
				"for s in monitoring/x flux-system/flux-system; do kubectl -n ${s%/*} get secret ${s#*/} -o json | jq -c '.data|keys'; done",
			"Logged in with bao as platform-admin, please run and paste the output:\n\n" +
				"```sh\nfor p in a/b c/d; do printf '%s: ' $p; bao kv get -mount=kv -format=json $p | jq -c '.data.data|keys'; done\n```\n\n" +
				"And on -mgmt, the same for the Secrets today:\n" +
				"```sh\nfor s in monitoring/x flux-system/flux-system; do kubectl -n ${s%/*} get secret ${s#*/} -o json | jq -c '.data|keys'; done\n```"},
		{"consecutive lines and a continuation are one fence, the prompt goes",
			"Run:\n$ make up\nkubectl get pods \\\n  -A\nThen tell me.",
			"Run:\n```sh\nmake up\nkubectl get pods \\\n  -A\n```\nThen tell me."},
		{"prose that starts with a tool name stays", "git is fine, the branch is pushed.\nhelm chart 0.3.0 is out.", ""},
		{"inline code stays", "Run `kubectl get pods -A` and paste it.", ""},
		{"a list item stays", "- kubectl get pods -A", ""},
		{"an existing fence stays", "```\nkubectl get pods -A\n```\nfor x in a; do echo $x; done", "```\nkubectl get pods -A\n```\n```sh\nfor x in a; do echo $x; done\n```"},
		{"a line ending in a colon is prose", "curl --help says:", ""},
	} {
		want := c.want
		if want == "" {
			want = c.in
		}
		if got := fenceCommands(c.in); got != want {
			t.Errorf("%s:\n%s\nwant\n%s", c.name, got, want)
		}
	}
}
