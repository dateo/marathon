---
type: Howto
title: "How do I dictate a message to an agent?"
description: "Speak instead of type: the microphone in the web UI's chat box with whisper.cpp on your own stack (SPEECH_TO_TEXT=on), and on the iPhone dictation on the phone itself; the models, HTTPS, what it costs and what to do when it does not work."
tags: [howto, speech-to-text, dictation, whisper, web-ui, ios]
aliases: [speech to text, voice input, dictation, whisper, microphone, Spracheingabe, SPEECH_TO_TEXT, SPEECH_TO_TEXT_APP]
status: stable
generated: {by: claude-code/opus-5-5, at: "2026-12-03T17:00:00Z"}
sources:
  - {id: compose-speech, resource: ../../compose.speech.yaml, title: "The whisper service, speech-net and the broker's WHISPER_URL"}
  - {id: whisper, resource: ../../whisper/Dockerfile, title: "The pinned whisper.cpp release, the models and their checksums"}
  - {id: transcribe, resource: ../../broker/transcribe.go, title: "/api/transcribe, the size limit, the language and two at a time"}
  - {id: dictate, resource: ../../broker/webui/src/components/dictate.jsx, title: "The microphone button, recording and its messages"}
  - {id: dictation, resource: ../../broker/webui/src/lib/dictation.js, title: "WAV at 16 kHz and why the microphone cannot be used"}
  - {id: agents-config, resource: ../../scripts/agents-config.py, title: "The SPEECH_TO_TEXT switch and COMPOSE_FILE"}
  - {id: env-example, resource: ../../.env.example, title: "The speech settings and their defaults"}
  - {id: compose, resource: ../../compose.yaml, title: "The broker's SPEECH_TO_TEXT_APP"}
  - {id: envinput, resource: ../../tui/envinput.go, title: "The switches and the model choices of the .env editors"}
---

# How do I dictate a message to an agent?

Tap the microphone beside the chat box, speak, and tap the square to stop. The text lands in the
box, where you read and correct it before you send it.[^dictate] Nothing of the speech goes to an outside
service, and it costs no tokens: the agent gets only the text you send, as if you had typed it.

- **In the web UI** the recording is turned into text by whisper.cpp on your own stack. Switch it
  on first, see below.
- **In the iPhone app** the phone does it itself (Apple's on-device recognition): nothing to set
  up on the stack. See the app's guide, "How do I dictate a message?".

The two have separate switches in `.env`, also on the web UI's **Settings** page under **Speech to
text**:

| Setting | Default | Where |
|---|---|---|
| `SPEECH_TO_TEXT` | `off` | The web UI's microphone (whisper on the stack) |
| `SPEECH_TO_TEXT_APP` | `on` | The iPhone app's microphone (on the phone; `off` hides it)[^compose] |

- **Without either**, the microphone of the phone's keyboard also works in the web UI's chat box.

# How do I switch it on for the web UI?

1. In `.env`, set `SPEECH_TO_TEXT=on` (stackctl's Env tab or the web UI's **Settings** page edit it
   too).[^envinput]
2. Run `make up`.

`make up` runs `scripts/agents-config.py`, which adds `compose.speech.yaml` to `COMPOSE_FILE`.[^agents-config]
Compose builds the `whisper` service: whisper.cpp v1.9.5 from source for this machine's CPU, with
one model baked in, checked against its SHA-256.[^whisper] The first build takes a few minutes and
downloads the model once. The broker then gets `WHISPER_URL` and the chat box its
microphone.

| Setting | Default | What it does |
|---|---|---|
| `SPEECH_TO_TEXT` | `off` | `on` adds the whisper service and the web UI's microphone |
| `WHISPER_MODEL` | `small` | The model: `base`, `small`, `medium-q5_0`, `large-v3-turbo-q5_0` or `large-v3-turbo-q8_0`. Larger models are more accurate (German and technical words) and much slower. A change takes effect with `make up` |
| `WHISPER_THREADS` | `8` | CPU threads per recording[^env-example] |

whisper always works on a 30-second window, so a short message takes about as long as a long
one. Measured on a 16-core machine with 8 threads, whisper.cpp's 11-second sample took 2.8
seconds with `small` (about 490 MB) and 22 seconds with `large-v3-turbo-q5_0` (about 550 MB,
with 4 threads); both wrote the sentence correctly. Try the larger model when `small` gets
German or technical words wrong and the wait is worth it. Two recordings are turned into text at
a time; more wait.[^transcribe]

# Why is the microphone grey?

Browsers give the microphone only to pages on HTTPS or on `localhost`. The broker itself speaks
plain HTTP, so on its VPN address (`http://10.…:8791`) the button stays grey and its tooltip
says "The microphone needs HTTPS".[^dictation] Open the web UI through an HTTPS address in front of the
broker (your reverse proxy, or `tailscale serve`), or on the machine itself through
`localhost`. On the iPhone, the app dictates without any of this.

When the button is missing altogether, speech to text is off (`SPEECH_TO_TEXT`), or the broker
was not recreated since.

# How does it work?

```mermaid
sequenceDiagram
  participant B as Browser
  participant K as session-broker
  participant W as whisper
  B->>B: record (MediaRecorder), stop
  B->>B: decode and resample to 16 kHz mono WAV
  B->>K: POST /api/transcribe {audio, language: auto}
  K->>W: POST /inference (speech-net)
  W-->>K: {text}
  K-->>B: {text}
  B->>B: text into the chat box
```

- The browser turns the recording into 16 kHz WAV itself, so whisper needs no converter. A
  recording stops by itself after 4 minutes.
- whisper detects the language (`auto`); German and English both work.
- `whisper` is on its own network, `speech-net`, with the broker only: the agents cannot reach
  it, and it has no route out. It runs without capabilities, on a read-only file system, as an
  unprivileged user.[^compose-speech]
- Nothing is stored or logged: not the audio, not the text. The text reaches the agent only when
  you send it.

# What if it does not work?

| Message | What it means | What to do |
|---|---|---|
| "The microphone needs HTTPS …" (tooltip, button grey) | The page is on plain HTTP | Open the web UI over HTTPS or `localhost`, see above |
| "The microphone is blocked for this page …" | The browser was told not to allow the microphone | Allow it in the browser's site settings, then tap again |
| "Not transcribed: whisper: did not answer (is the whisper service running?)" | `whisper` is not running, or is still starting | `docker compose ps whisper`; `docker compose logs whisper` |
| "Not transcribed: … too long …" | Over about 4 minutes | Dictate in parts |
| "Nothing was understood …" | Silence, or too quiet | Speak longer or closer to the microphone |
| `make up` stops at `whisper` with `WHISPER_MODEL=…: choose …` | A model name the image does not know | Use one of the names in the table above |
| `make up` stops at `whisper` with `sha256sum: WARNING: 1 computed checksum did NOT match` | The downloaded model is not the one pinned | Try again; if it stays, the model on Hugging Face changed: report it |

# How do I switch it off in the iPhone app?

Set `SPEECH_TO_TEXT_APP=off` and apply (Settings, **Apply to the containers**, or `make up`): the
broker reports it in `GET /api/transcribe` (`app`), and the app hides its microphone the next time a
conversation opens. The web UI's microphone does not change.

# How do I switch it off in the web UI?

Set `SPEECH_TO_TEXT=off` and run `make up`. `compose.speech.yaml` leaves `COMPOSE_FILE`, the
`whisper` container is removed and the microphone disappears from the web UI. The image
`local/whisper` stays until you remove it (`docker image rm local/whisper`).

[^compose-speech]: `compose.speech.yaml`: the `whisper` service, `speech-net` (internal), its hardening and the broker's `WHISPER_URL`.
[^whisper]: `whisper/Dockerfile`: the pinned whisper.cpp release, the models and their checksums, the unprivileged user.
[^transcribe]: `broker/transcribe.go`: `/api/transcribe`, the size limit, the language check, two at a time and the `app` switch.
[^dictate]: `broker/webui/src/components/dictate.jsx`: the microphone button, recording, the messages.
[^dictation]: `broker/webui/src/lib/dictation.js`: WAV at 16 kHz, the 4-minute limit, why the microphone cannot be used.
[^agents-config]: `scripts/agents-config.py`: the `SPEECH_TO_TEXT` switch and `COMPOSE_FILE`.
[^env-example]: `.env.example`: `SPEECH_TO_TEXT`, `SPEECH_TO_TEXT_APP`, `WHISPER_MODEL`, `WHISPER_THREADS` and their defaults.
[^compose]: `compose.yaml`: the broker's `SPEECH_TO_TEXT_APP`, default `on`.
[^envinput]: `tui/envinput.go`: the switches and the model drop-down when editing `.env`.
