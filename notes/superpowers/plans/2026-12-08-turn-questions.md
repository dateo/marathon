# Turn Questions Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The open points of a finished turn reach the person's phei channels as one question, and an answer given there is typed into the session as the next prompt.

**Architecture:** phei gets three small REST endpoints (ask for a session, read a question, withdraw it) and a `source` on questions. marathon's broker asks phei 15 s after a finished turn with open points shows up, keeps the question's id on the inbox item, leaves `source: "turn"` questions out of its phei mirror, types a phei answer into the pane, and withdraws the question when the turn is settled otherwise.

**Tech Stack:** Go (phei, marathon broker), Python unittest for docs.

**Spec:** `notes/superpowers/specs/2026-12-08-turn-questions-design.md`

## Global Constraints

- Repositories: phei at `~/src/github.com/dateo/phei` on a branch `feat/turn-questions` made from `github/main` (local `main` is stale: never use it); marathon at `~/claude-compose-stack-v3` on `feat/turn-questions` made from `origin/main`.
- Commits: plain `git commit`, conventional subjects (`feat(…): …`), no Co-Authored-By or "Generated with" lines. Subagents do not commit; the main session commits, every commit call ending in `; cd /tmp`.
- Tests: phei `go vet ./... && go test -race ./...`; marathon `cd broker && go vet ./... && go test ./...`, `cd broker/webui && npx vitest run`, `python3 -m unittest discover -s tests` (as CI runs it).
- Only turns with open points are asked; a turn without any gets no question.
- Ask 15 s after the item appears (`turnAskAfter = 15 * time.Second`), only if the item is still pending, has a pane and has no phei question yet.
- Question timeout 24 h (`timeout_seconds: 86400`); it then expires quietly and the inbox item stays.
- `source: "turn"` marks these questions in phei; any other source is an agent's question.
- Docs: each changed behavior gets a line in the repo's `docs/log.md` under `## 2026-12-08`; marathon how-to pages keep their front matter and `[^…]` footnotes (tests/test_docs.py checks them).

## Review Focus

- A turn answered in the inbox within 15 s: no phei question is ever made (Task 3 test).
- The same decision answered on the phone and in the inbox at once: Claude gets one reply, not two (Task 4: a settled question whose item is already gone sends nothing).
- A broker restart while a turn question is open: the restored item is linked to it again, not given a second question, and the question is not withdrawn (Task 4 test).
- phei down or refusing the ask (no such session, 403): the inbox item stays as it is, the failure is logged once, no retry loop (Task 3 test).
- A `multi` point or several points: the form's answer maps back to the right points, unanswered fields skipped (Task 2 test).

---

### Task 1: phei – ask for a session, read and withdraw a question

**Files:**
- Modify: `internal/broker/types.go` (`AskRequest`, `QuestionView`), `internal/broker/broker.go` (`Ask` copies `Source`)
- Modify: `internal/web/server.go` (routes), create `internal/web/turnquestion.go`
- Test: `internal/web/turnquestion_test.go`
- Docs: `docs/log.md`, the REST section of the README (or the doc that lists `POST /api/questions/{id}/answer`)

**Interfaces:**
- Produces:
  - `AskRequest.Source string`, `QuestionView.Source string` (`json:"source,omitempty"`); `Ask` sets `QuestionView.Source = req.Source`.
  - `POST /api/sessions/{session}/questions` (`s.admin`): body `{prompt, kind, options: [{id,label}], schema, timeout_seconds, urgency, source}`; 201 with the `QuestionView`; 404 for an unknown session (`writeBrokerErr` of `ErrNotFound`), 400 for a bad kind.
  - `GET /api/questions/{id}` (`s.authed`): the `QuestionView` of the caller's principal (`Broker.Question(p, id)`), 404 otherwise.
  - `DELETE /api/questions/{id}` (`s.admin`): `Broker.Cancel(ctx, q.SessionID, id)`; 200 with the view; 409 (`ErrSettled`) when already settled.

- [ ] **Step 1: Write the failing test** `TestTurnQuestionEndpoints` in `internal/web/turnquestion_test.go`, with the server set up as in `comment_test.go`:
  - open hook session `cc-s1` for the user; `POST /api/sessions/cc-s1/questions` with `{"prompt":"claude-4 finished","kind":"confirm","source":"turn","timeout_seconds":86400}` → 201, `source == "turn"`, `sessionId == "cc-s1"`, `expires` ≈ now+24h.
  - `GET /api/questions/{id}` → 200, `status == "pending"`.
  - answer it (`POST /api/questions/{id}/answer` `{"value":true,"comment":"go"}`), then `GET` → `status == "answered"`, `answer.value == true`, `answer.comment == "go"`.
  - a second question, `DELETE /api/questions/{id}` → 200, `status == "cancelled"`; again → 409.
  - `POST /api/sessions/cc-nope/questions` → 404; with an agent token (not admin) → 403.
- [ ] **Step 2: Run it:** `go test -race ./internal/web -run TestTurnQuestionEndpoints` — FAIL (404 for the route).
- [ ] **Step 3: Implement** the fields, the three handlers in `turnquestion.go`, the routes next to `POST /api/questions/{id}/answer`.
- [ ] **Step 4: Run** `go vet ./... && go test -race ./...` — PASS.
- [ ] **Step 5: Docs** – the three endpoints where the answer endpoint is documented; `docs/log.md`: "**New**: `POST /api/sessions/{session}/questions`, `GET` and `DELETE /api/questions/{id}`: a client such as marathon asks for a session and follows the question; questions carry a `source`."
- [ ] **Step 6: Commit** `feat(questions): ask for a session, read and withdraw a question over REST`.

### Task 2: marathon – the question for a finished turn, and its answer as a reply

**Files:**
- Create: `broker/turnask.go`
- Modify: `broker/inbox.go` (`Item.PheiQuestion string json:"pheiQuestion,omitempty"`), `broker/phei.go` (`pheiQuestion.Source string json:"source"`, `Answer *struct{Value json.RawMessage; Comment string}` with `json:"answer"`)
- Test: `broker/turnask_test.go`

**Interfaces:**
- Produces:
  - `type turnAsk struct { Prompt string; Kind string; Options []map[string]string; Schema map[string]any; TimeoutSeconds int; Source string }` with JSON names `prompt, kind, options, schema, timeout_seconds, source`.
  - `func turnQuestion(it Item) (turnAsk, bool)`: false without open points. Points are `it.OpenPoints` (fall back to `classifyOpenPoint` of each `it.OpenItems` entry, as the surface does).
  - `func turnReply(it Item, value json.RawMessage, comment string) (string, error)`: the text to type in, via `ComposeReply(texts, answers, comment)`.
- Mapping (the spec's): one `yesno` point → `confirm`; one `choice` point → `choice` with `options` `{id: o, label: o}`; anything else (a `multi`, `text`, `note`, or several points) → `form`, `schema` a flat object with properties `p0`, `p1`, … (yesno → `{"type":"boolean","title":<text>}`, choice → `{"type":"string","enum":opts,"title":…}`, multi → `{"type":"array","items":{"type":"string","enum":opts},"title":…}`, text/note → `{"type":"string","title":…}`), none required. Prompt: `"**<agent>** finished: <it.Summary>"` plus `"\n\n"` and the points numbered `1. <text>`. `TimeoutSeconds: 86400`, `Source: "turn"`.
- Answers back: confirm `true`/`false` → `"Yes"`/`"No"`; choice → the option string (accept a string or a one-element list); form → per `pN`: boolean → Yes/No, string as is, array joined with `", "`; missing or empty → `""` (skipped by `ComposeReply`).

- [ ] **Step 1: Write the failing tests** in `turnask_test.go`:
  - `TestTurnQuestionKinds`: one yes/no point (`"Turn on auto-merge for !1125? [yes | no]"`) → kind `confirm`; one point `"Which database? [Postgres | SQLite]"` → `choice` with options Postgres, SQLite; two points (yes/no and text) → `form` with `p0` boolean and `p1` string; a `multi` point → `form` with `p0` array; no points → false. The prompt starts with `"**claude-4** finished: "` and lists `"1. "`.
  - `TestTurnReply`: confirm `true` with comment `"after lunch"` → `ComposeReply([text], ["Yes"], "after lunch")`; form `{"p0":false,"p1":"v2"}` → answers `["No","v2"]`; form `{"p1":"v2"}` → `["","v2"]`; multi `{"p0":["a","b"]}` → `"a, b"`; a malformed value → error.
- [ ] **Step 2: Run** `go test ./ -run 'TestTurnQuestionKinds|TestTurnReply'` — FAIL (undefined).
- [ ] **Step 3: Implement** `turnask.go` and the two fields.
- [ ] **Step 4: Run** `go vet ./... && go test ./...` — PASS.
- [ ] **Step 5: Commit** `feat(inbox): a finished turn's open points as a phei question, and its answer as a reply`.

### Task 3: marathon – ask phei 15 s after a finished turn

**Files:**
- Modify: `broker/turnask.go` (asker), `broker/main.go` (chain `b.store.onAdd`: push, then the asker), `broker/phei_test.go` (`fakePhei` gets `POST /api/sessions/{session}/questions`, `GET` and `DELETE /api/questions/{id}`, recording calls in `f.asked`, `f.cancelled`)
- Test: `broker/turnask_test.go`

**Interfaces:**
- Consumes: `turnQuestion` (Task 2); phei's `POST /api/sessions/{session}/questions` (Task 1).
- Produces: `func (b *Broker) turnAdded(it Item)` (the `onAdd` hook; only queues), `const turnAskAfter = 15 * time.Second` (a `Broker` field `turnAfter time.Duration` defaulting to it, so tests set it short), `func (b *Broker) askTurn(ctx context.Context, id string) error`: looks the item up; asks only if it is `Kind == "idle"`, `Status == "pending"`, `Pane != ""`, `PheiQuestion == ""`, `SessionID != ""`, `b.phei.on()`, and `turnQuestion` is true; POSTs to `/api/sessions/cc-<SessionID>/questions`; stores the id with `b.store.Update(id, …)` and rebuilds the item's `A2UI` (as `SyncSuggestions` does: `Update` does not).

- [ ] **Step 1: Write the failing test** `TestTurnAsksPhei`: `turnAfter = 50ms`; a Stop with `"Still open:\n- Turn on auto-merge for !1125? [yes | no]"` (as `TestIdleReplyRelay`); after ~200 ms `f.asked` has one body with `kind == "confirm"`, `source == "turn"`, path session `cc-s9`; the item's `PheiQuestion` is the returned id. Second case: a Stop, then at once the item's reply action (as in `TestIdleReplyRelay`) → after 200 ms `f.asked` is empty. Third: a Stop without open points → nothing asked. Fourth: fake phei answers the POST with 404 → item unchanged, no second POST within 300 ms.
- [ ] **Step 2: Run** `go test ./ -run TestTurnAsksPhei` — FAIL.
- [ ] **Step 3: Implement** `turnAdded` (a goroutine per item sleeping `b.turnAfter`, or a queue like `pusher.run`) and `askTurn`; failures `log.Printf("phei: turn question for %s not asked: %v", …)` once per item.
- [ ] **Step 4: Run** `go vet ./... && go test ./...` — PASS.
- [ ] **Step 5: Commit** `feat(inbox): ask phei about a finished turn's open points after 15 s`.

### Task 4: marathon – follow turn questions in the phei sync

**Files:**
- Modify: `broker/phei.go` (`syncPhei`), `broker/main.go` (extract the idle reply of `handleAction` into `func (b *Broker) sendIdleReply(it Item, text, via string) error`, used by both)
- Test: `broker/turnask_test.go`

**Interfaces:**
- Consumes: `turnReply` (Task 2), `Item.PheiQuestion` (Task 3), phei `GET`/`DELETE /api/questions/{id}` (Task 1).
- Behavior in `syncPhei`, in this order, for questions with `Source == "turn"` (never added to the inbox as `ask` items):
  1. **Settled:** a pending idle item's `PheiQuestion` is no longer among phei's open questions → `GET /api/questions/{id}`; `answered` → `turnReply`, `sendIdleReply(it, text, "phei")`, which removes the item as an inbox reply does; `expired`/`cancelled` → clear `PheiQuestion`, keep the item.
  2. **Relink:** an open turn question whose session (`cc-` stripped) has a pending idle item without `PheiQuestion` → set it (after a broker restart).
  3. **Orphaned:** an open turn question that no pending idle item holds → `DELETE /api/questions/{id}` (answered in the inbox, typed in the terminal, a new turn).

- [ ] **Step 1: Write the failing test** `TestTurnQuestionFollowsPhei`:
  - item asked (as Task 3); fake phei marks the question answered `{value: true, comment: "go"}` and drops it from `/api/inbox` → after a sync the relay gets one reply delivery whose text is `ComposeReply([point], ["Yes"], "go")`, and the item is gone; another sync sends nothing more.
  - item asked; the item is answered in the inbox (reply action) → next sync: `f.cancelled` holds the question id.
  - restart: a new harness whose inbox has the idle item without `PheiQuestion`, fake phei listing the open turn question for `cc-s9` → after a sync the item's `PheiQuestion` is set, `f.cancelled` empty, no `ask` item in the inbox.
  - an open turn question never shows as an `ask` item.
- [ ] **Step 2: Run** `go test ./ -run TestTurnQuestionFollowsPhei` — FAIL.
- [ ] **Step 3: Implement** the three steps and `sendIdleReply`.
- [ ] **Step 4: Run** `go vet ./... && go test ./...`, then vitest and `python3 -m unittest discover -s tests` — PASS (except `IosDeviceTests.test_order_is_kept_with_an_override` on a checkout with a local `compose.override.yaml`).
- [ ] **Step 5: Docs** – `docs/how-to/answer-the-inbox.md`: a short section "Do open points reach my phone?" (15 s, the kinds, answering there types the reply in, answering anywhere else withdraws it) with a `[^turnask]` footnote on `broker/turnask.go` and its `sources` entry; `docs/log.md` line; `docs/developer/broker-api.md` if it lists the phei calls.
- [ ] **Step 6: Commit** `feat(inbox): a turn question answered in phei goes to Claude; answered elsewhere it is withdrawn`.

### Task 5: end to end

- [ ] **Step 1:** check out phei `feat/turn-questions` (PHEI_SRC builds that checkout) and marathon `feat/turn-questions`; deploy with `env -i PATH=$PATH HOME=$HOME USER=$USER XDG_RUNTIME_DIR=/run/user/1000 UP_WAIT=600 make -C ~/claude-compose-stack-v3 up`.
- [ ] **Step 2:** in a scratch session, end a turn with `Still open:\n- Is this a test? [yes | no]`; after 15 s phei's inbox (`/api/phei/…` or phei's web) shows the question with `source: "turn"` and the marathon inbox shows only the finished turn; answer it in phei → the pane gets "Answers to the open points: 1. … Yes", the item goes.
- [ ] **Step 3:** repeat, answer in the marathon inbox → phei shows the question cancelled.
