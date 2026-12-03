package main

// Speech to text for the web UI's microphone button: the browser records,
// turns the recording into 16 kHz mono WAV itself and sends it here as JSON
// (browser writes must be JSON); the broker hands it to whisper.cpp on this
// machine (SPEECH_TO_TEXT=on, compose.speech.yaml) and answers with the text.
// The audio never leaves the stack and nothing of it is kept or logged.
//
//	GET  /api/transcribe   {on, web, app}: whether dictation is on in the web UI
//	                       (web, and on for older clients: whisper runs) and
//	                       in the iPhone app (app: SPEECH_TO_TEXT_APP, on device)
//	POST /api/transcribe   {audio: base64 WAV, language: "auto"|"de"|…} → {text}

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

const (
	// transcribeMaxAudio bounds one recording: about 4 minutes of 16 kHz
	// 16-bit mono WAV (32 KB a second).
	transcribeMaxAudio = 8 << 20
	transcribeTimeout  = 3 * time.Minute
)

var transcribeLang = regexp.MustCompile(`^(auto|[a-z]{2,3})$`)

// transcribeSlots lets two recordings run at once; more wait their turn, so
// whisper does not share the CPU between many.
var transcribeSlots = make(chan struct{}, 2)

func whisperURL() string { return strings.TrimRight(os.Getenv("WHISPER_URL"), "/") }

// appDictation: the iPhone app's microphone, on unless SPEECH_TO_TEXT_APP is
// off. The app dictates on the phone, so this switch costs the stack nothing.
func appDictation() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SPEECH_TO_TEXT_APP"))) {
	case "off", "false", "0", "no":
		return false
	}
	return true
}

func (b *Broker) handleTranscribeInfo(w http.ResponseWriter, _ *http.Request) {
	web := whisperURL() != ""
	writeJSON(w, http.StatusOK, map[string]any{"on": web, "web": web, "app": appDictation()})
}

func (b *Broker) handleTranscribe(w http.ResponseWriter, r *http.Request) {
	base := whisperURL()
	if base == "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"off": true,
			"error": "Speech to text is off: set SPEECH_TO_TEXT=on in .env and run make up"})
		return
	}
	var in struct{ Audio, Language string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, transcribeMaxAudio*4/3+4096)).Decode(&in); err != nil {
		fail(w, http.StatusRequestEntityTooLarge, "the recording is too long or unreadable: at most about 4 minutes")
		return
	}
	audio, err := base64.StdEncoding.DecodeString(in.Audio)
	if err == nil && len(audio) > transcribeMaxAudio {
		fail(w, http.StatusRequestEntityTooLarge, "the recording is too long: at most about 4 minutes")
		return
	}
	if err != nil || len(audio) < 44 || string(audio[:4]) != "RIFF" || string(audio[8:12]) != "WAVE" {
		fail(w, http.StatusBadRequest, "audio must be a WAV file, base64-encoded")
		return
	}
	lang := strings.ToLower(strings.TrimSpace(in.Language))
	if lang == "" {
		lang = "auto"
	}
	if !transcribeLang.MatchString(lang) {
		fail(w, http.StatusBadRequest, "language must be auto or a language code such as de or en")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), transcribeTimeout)
	defer cancel()
	select {
	case transcribeSlots <- struct{}{}:
		defer func() { <-transcribeSlots }()
	case <-ctx.Done():
		fail(w, http.StatusServiceUnavailable, "speech to text is busy; try again")
		return
	}
	text, err := whisperTranscribe(ctx, base, audio, lang)
	if err != nil {
		fail(w, http.StatusBadGateway, "whisper: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": text})
}

// whisperTranscribe posts audio to whisper-server's /inference and returns
// the text, without the blank-audio markers whisper writes for silence.
func whisperTranscribe(ctx context.Context, base string, audio []byte, lang string) (string, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "audio.wav")
	_, _ = fw.Write(audio)
	_ = mw.WriteField("response_format", "json")
	_ = mw.WriteField("language", lang)
	_ = mw.WriteField("temperature", "0.0")
	_ = mw.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/inference", &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("no answer within %s", transcribeTimeout)
		}
		return "", fmt.Errorf("did not answer (is the whisper service running?)")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out struct{ Text, Error string }
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode != http.StatusOK || out.Error != "" {
		msg := out.Error
		if msg == "" {
			msg = strings.TrimSpace(string(raw))
		}
		return "", fmt.Errorf("%s %s", resp.Status, msg)
	}
	return cleanTranscript(out.Text), nil
}

// whisperMarker matches the bracketed notes whisper writes instead of
// speech: [BLANK_AUDIO], [Music], [Applaus], …
var whisperMarker = regexp.MustCompile(`\[[^\]\n]{1,40}\]`)

func cleanTranscript(s string) string {
	return strings.Join(strings.Fields(whisperMarker.ReplaceAllString(s, " ")), " ")
}
