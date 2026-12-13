package main

import "testing"

func TestEnvInputFor(t *testing.T) {
	if in := envInputFor("SPEECH_TO_TEXT", "off"); in == nil || in.Type != "switch" || in.Choices[0].Value != "off" || in.Choices[1].Value != "on" {
		t.Fatalf("SPEECH_TO_TEXT: %+v", in)
	}
	if in := envInputFor("WHISPER_MODEL", "small"); in == nil || in.Type != "choice" || len(in.Choices) != 5 {
		t.Fatalf("WHISPER_MODEL: %+v", in)
	}
	if in := envInputFor("BROKER_PORT", "8791"); in == nil || in.Type != "number" || *in.Min != 1 || *in.Max != 65535 {
		t.Fatalf("BROKER_PORT: %+v", in)
	}
	if in := envInputFor("QEMU_MAX_VMS", "2"); in == nil || in.Type != "number" || *in.Min != 0 || in.Max != nil {
		t.Fatalf("a whole-number default: %+v", in)
	}
	if in := envInputFor("SENTRY_BASE_URL", ""); in == nil || in.Type != "url" {
		t.Fatalf("a URL key: %+v", in)
	}
	if in := envInputFor("BROKER_BIND", "127.0.0.1"); in == nil || in.Type != "choice" || in.Choices[0].Value != "127.0.0.1" {
		t.Fatalf("BROKER_BIND: %+v", in)
	}
	if in := envInputFor("BROKER_TOKEN", "1234"); in != nil {
		t.Fatalf("a secret gets the password field: %+v", in)
	}
	if in := envInputFor("GITLAB_PROJECT", "dateo/x"); in != nil {
		t.Fatalf("free text: %+v", in)
	}
}

func TestValidateChoices(t *testing.T) {
	for _, c := range []struct{ key, value, want string }{
		{"SPEECH_TO_TEXT", "on", ""},
		{"SPEECH_TO_TEXT", "yes", "off | on"},
		{"SPEECH_TO_TEXT_APP", "off", ""},
		{"WHISPER_MODEL", "tiny", "base | small | medium-q5_0 | large-v3-turbo-q5_0 | large-v3-turbo-q8_0"},
		{"BROKER_OIDC_ONLY", "", ""},
		{"BROKER_OIDC_ONLY", "on", "false | true"},
		{"DIND_REGISTRY", "", ""},
		{"DIND_REGISTRY", "docker.io", ""},
		{"DIND_REGISTRY", "https://x/", "a registry host, e.g. docker.io"},
	} {
		if got := Validate(t.TempDir(), c.key, c.value); got != c.want {
			t.Errorf("Validate(%s=%q) = %q, want %q", c.key, c.value, got, c.want)
		}
	}
}
