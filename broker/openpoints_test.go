package main

import (
	"reflect"
	"testing"
)

func TestClassifyOpenPoint(t *testing.T) {
	cases := []struct {
		in   string
		kind string
		opts []string
	}{
		{"After clicking a cluster name, do you land on Keycloak, and does the cluster load after the login?", "yesno", []string{"Yes", "No"}},
		{"Should Headlamp open exanio-genesis-test on start instead of the overview, if v0.46 supports it?", "yesno", []string{"Yes", "No"}},
		{"`k8s-dev-developer` has no role on the CAPI clusters yet. Should it get `edit` cluster-wide, or nothing?", "choice", []string{"Get edit cluster-wide", "Nothing"}},
		{"Management cluster memory: give the k3s servers more RAM, or reserve memory for k3s (`system-reserved`/`kube-reserved`)?", "choice",
			[]string{"Give the k3s servers more RAM", "Reserve memory for k3s (system-reserved/kube-reserved)"}},
		{"Secrets to rotate later: `opsanio-degustator-gun-kubernetes`, `foedus`. Plus item 2: remove `realm-admin` from `foedus`.", "note", nil},
		{"Which port should the API use?", "text", nil},
		{"Give k3s more RAM or reserve memory? [more RAM | reserve memory]", "choice", []string{"More RAM", "Reserve memory"}},
		{"Keep the old endpoint for one release? [yes | no]", "yesno", []string{"Yes", "No"}},
		{"Postgres or SQLite?", "choice", []string{"Postgres", "SQLite"}},
		{"Shall I commit these on a branch and open an MR, or do you want to build/push the two images and tweak the Dockerfiles first?", "choice",
			[]string{"Commit these on a branch and open an MR", "Build/push the two images and tweak the Dockerfiles first"}},
		{"Confirm scope: keep **both** targets, or DNP3 only / IEC 61850 only? (Profinet stays out unless you want an on-segment variant.)", "choice",
			[]string{"Keep both targets", "DNP3 only", "IEC 61850 only"}},
		{"Did you actually want the **attacker side** too — Caldera + caldera-ot as a red-team console (:8888) generating OT attack traffic into your opsanio detection pipeline? That's a separate app, not done here.", "yesno", []string{"Yes", "No"}},
	}
	for _, c := range cases {
		p := classifyOpenPoint(c.in)
		if p.Kind != c.kind || !reflect.DeepEqual(p.Options, c.opts) {
			t.Errorf("%q\n  got %s %q\n want %s %q", c.in, p.Kind, p.Options, c.kind, c.opts)
		}
	}
	if p := classifyOpenPoint("Keep it? [yes | no]"); p.Text != "Keep it?" {
		t.Errorf("the option list stays in the text: %q", p.Text)
	}
}

func TestMergeAnswers(t *testing.T) {
	got := mergeAnswers(3, []any{[]any{"Yes"}, []any{}, []any{"DNP3 only"}}, []string{"", "port 8443", " keep the build files "})
	want := []string{"Yes", "port 8443", "DNP3 only — keep the build files"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
	reply := ComposeReply([]string{"Keep it? [yes | no]", "Port?", "Scope?"}, got, "")
	if reply != "Answers to the open points:\n1. Keep it? [yes | no]\n   Yes\n2. Port?\n   port 8443\n3. Scope?\n   DNP3 only — keep the build files" {
		t.Fatalf("reply %q", reply)
	}
}
