# Open points of a finished turn as phei questions

## Why

A turn that ends with a "Still open:" list reaches only marathon's inbox, as
fields on the finished-turn item. Nothing reaches the phone: marathon's own
push (APNs) has no key on this stack, and phei, whose web push the phone gets,
sends only questions and run events. In the question mode "mirror", phei ends
the run of a finished turn quietly (`internal/hooks/claudecode.go`, `stop`).
So a decision the agent waits for ("Turn on auto-merge for !1125? [yes | no]")
waits unseen until someone opens the inbox.

Goal: the open points of a finished turn reach the person's phei channels as
a question, and an answer given there goes to Claude as the next prompt, as
if typed into the inbox.

Non-goals: a message for every finished turn (only turns with open points);
marathon's own APNs push; changing the question modes.

Anti-goals: the same decision shown twice in the inbox; an answer sent to
Claude twice; a question left open on the phone after it was answered in the
inbox or the terminal.

## Approaches

- **A1, phei asks at Stop.** phei's Stop hook parses "Still open:" itself and
  asks. Two parsers (Go in both repos) that drift; the broker's classification
  (yes/no, choice, multi, text, report_turn's options) would be copied.
- **A2, the broker asks through a new phei endpoint (chosen).** The broker
  already parses and classifies open points, also those `report_turn` sends.
  phei gets a small, generic endpoint to ask a question for a session; the
  broker uses it, and types the answer into the pane, as it does for inbox
  replies.
- **C, the broker calls phei's MCP `ask_user` posing as the session.** Fragile
  (phei maps MCP connections to sessions by process headers); ruled out.

## Design (A2)

### phei

- `POST /api/sessions/{session}/questions` (admin token): opens a question for
  the session as `ask_user` does (kind, prompt, options, schema, urgency,
  timeout), with `source: "turn"` so clients can tell it from an agent's
  question. The session must exist; phei routes it by the user's question
  mode and routes, like any question. Returns the question.
- `GET /api/questions/{id}`: the question with its status and answer, so a
  client that missed the `question.settled` event can look.
- `DELETE /api/questions/{id}` (admin): withdraws it (`Broker.Cancel`), for
  a turn answered elsewhere.

### marathon broker

- When a finished-turn item with open points is still open after 15 s (the
  person often answers at once), and has a pane, the broker asks phei for
  `cc-<session>`. Spawned team sessions get no finished-turn item at all
  (their turns go to the leader), so they are left out by themselves.
  - one point, yes/no → `confirm`; one point with options → `choice`
    (`multi` → choice with several allowed): these get buttons on web push;
  - otherwise → `form`, one field per point (boolean, enum, array of enum,
    string; all optional); web push opens phei's `/q/{id}` page for it.
  - Prompt: "**claude-4** finished: <summary>", the points as the
    question's text.
- The item keeps the phei question's id (`PheiQuestion`). The phei mirror
  (`syncPhei`) skips that question, so the inbox shows the decision once, on
  the finished-turn item.
- Answered in phei (phone, phei's web page): the broker sees it settle (its
  poll, `GET /api/questions/{id}` for the answer), builds the reply as the
  inbox does (`ComposeReply`: "Answers to the open points: …", the comment
  appended), types it into the pane and removes the item.
- Answered in the inbox, or the session goes on (typed in the terminal, a new
  turn): the broker withdraws the phei question (`DELETE`).
- A broker restart keeps the link: the item is restored with its question id
  (restore.go), or the question is matched by session and `source: "turn"`.

## Decided by me (calls to check)

- Only turns with open points; a turn without any gets no question.
- 15 s before asking (marathon's own push waits 5 s): a turn answered in the
  inbox or the terminal right away never reaches the phone.
- Spawned team sessions are left out; a team leader's own turns are not.
- Question timeout: 24 h, then it expires quietly (the inbox item stays).
- No ask for a session without a pane (the answer could not be typed in).

## Left to the plan

Field names and JSON shapes, the exact poll/event handling, tests, docs.
