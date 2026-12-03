package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func wav(n int) []byte {
	b := make([]byte, 44+n)
	copy(b, "RIFF")
	copy(b[8:], "WAVE")
	return b
}

func TestTranscribe(t *testing.T) {
	var gotLang, gotFormat string
	var gotFile []byte
	w := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/inference" || r.ParseMultipartForm(1<<20) != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		gotLang, gotFormat = r.FormValue("language"), r.FormValue("response_format")
		f, _, _ := r.FormFile("file")
		gotFile, _ = io.ReadAll(f)
		w.Write([]byte(`{"text":" [BLANK_AUDIO]\n Bitte den Cache\n leeren. [Musik]"}`))
	}))
	t.Cleanup(w.Close)
	h := newHarness(t)
	call := func(method, body string) (int, map[string]any) {
		req, _ := http.NewRequest(method, h.ui.URL+"/api/transcribe", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer ui")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	audio := base64.StdEncoding.EncodeToString(wav(32000))

	t.Setenv("WHISPER_URL", "")
	t.Setenv("SPEECH_TO_TEXT_APP", "")
	if code, out := call("GET", ""); code != 200 || out["on"] != false || out["web"] != false || out["app"] != true {
		t.Fatalf("info off, the app on by default: %d %v", code, out)
	}
	t.Setenv("SPEECH_TO_TEXT_APP", "off")
	if code, out := call("GET", ""); code != 200 || out["app"] != false {
		t.Fatalf("app off: %d %v", code, out)
	}
	if code, out := call("POST", `{"audio":"`+audio+`"}`); code != 404 || out["off"] != true {
		t.Fatalf("off: %d %v", code, out)
	}

	t.Setenv("WHISPER_URL", w.URL+"/")
	if code, out := call("GET", ""); code != 200 || out["on"] != true || out["web"] != true || out["app"] != false {
		t.Fatalf("info on (web only): %d %v", code, out)
	}
	code, out := call("POST", `{"audio":"`+audio+`","language":"de"}`)
	if code != 200 || out["text"] != "Bitte den Cache leeren." {
		t.Fatalf("transcribe: %d %v", code, out)
	}
	if gotLang != "de" || gotFormat != "json" || len(gotFile) != 44+32000 {
		t.Fatalf("whisper got lang %q format %q file %d bytes", gotLang, gotFormat, len(gotFile))
	}
	if code, _ := call("POST", `{"audio":"`+audio+`"}`); code != 200 || gotLang != "auto" {
		t.Fatalf("default language: %d %q", code, gotLang)
	}
	for _, body := range []string{
		`{"audio":"` + base64.StdEncoding.EncodeToString([]byte("not a wav file at all, but long enough to pass the size check")) + `"}`,
		`{"audio":"%%%"}`,
		`{"audio":"` + audio + `","language":"de; rm"}`,
	} {
		if code, _ := call("POST", body); code != http.StatusBadRequest {
			t.Errorf("%.40s…: %d", body, code)
		}
	}
	big := base64.StdEncoding.EncodeToString(wav(transcribeMaxAudio + 1))
	if code, _ := call("POST", `{"audio":"`+big+`"}`); code != http.StatusRequestEntityTooLarge {
		t.Errorf("too long: %d", code)
	}
}

func TestCleanTranscript(t *testing.T) {
	for in, want := range map[string]string{
		"[BLANK_AUDIO]":              "",
		" Hallo (sagte er)  Welt ":   "Hallo (sagte er) Welt",
		"eins\n zwei [Applaus] drei": "eins zwei drei",
	} {
		if got := cleanTranscript(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
}
