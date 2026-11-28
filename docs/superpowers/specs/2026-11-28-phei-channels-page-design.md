# phei channels page: design

Date: 2026-11-28. Status: approved by the user (chat, 2026-11-28).

## Intent

See which channels phei reaches the user on, and how to add one, from the stack's web UI,
without reading phei's docs or hand-merging YAML that setup then overwrites.

## Goals

- A read-only **Channels** page: channels phei runs now (from phei's `GET /api/drivers`, via
  the broker) with their capabilities, marked internal or external cloud; the user's question
  mode.
- A **how-to card** per driver not running (mail, matrix, microsoft, rocketchat, signal,
  slack, whatsapp): config snippet (driver section, the user's address, a route), which
  secrets go where, the apply command, a link to phei's `docs/<driver>.md`.
- Config that survives setup: the user's channel settings in `phei/channels.yaml`, merged
  into `phei/phei.yaml` by `scripts/phei-config.py`; channel secrets in `phei/phei.env`,
  loaded by the phei service only.

## Non-goals

- No editing or writing config from the UI, no restart button (would need the host worker).
- No per-driver forms.

## Approaches

| | How | Chosen |
|---|---|---|
| A | Read-only page + how-to, channels in their own file merged by the setup script | **yes** (user) |
| B | Forms per driver, written by the host worker, phei restarted from the UI | no: 7 hand-built forms, worth it only with many channels in use |
| C | Generic YAML editor in the UI | no: still needs host-worker writes and restart, little gain over the how-to |

## Design

- `phei/channels.yaml` (git-ignored, optional), top-level keys `drivers:`, `addresses:`,
  `routes:` in phei's own format. `phei-config.py` copies `drivers:` to the top level of
  `phei.yaml` and puts `addresses:` / `routes:` under the single user (re-indented),
  replacing the default `routes: [inbox]` when `routes:` is given. No YAML library needed:
  blocks are copied as text. Missing file: today's output.
- `phei/phei.env` (git-ignored, optional): the phei service gets
  `env_file: {path: ./phei/phei.env, required: false}`.
- Broker: `GET /api/phei/channels` (UI listener, signed in) returns phei's `/api/drivers`
  and `/api/me` (question mode) through the broker's phei token; phei off or unreachable:
  a clear error the page shows.
- Web UI: page `#/channels` with the running list and the how-to cards. Internal vs external
  cloud is a fixed list in the UI: external = microsoft, slack, signal, whatsapp; internal =
  inbox, log, mail (own server), matrix, rocketchat (self-hosted).
- The how-to text per driver follows phei's docs at the current commit (required config
  keys and `*_env` secrets); snippets use placeholders, never real values.

## Testing

- Stack tests: `phei-config.py` merges `channels.yaml` (drivers at top level, addresses and
  routes under the user, default route replaced), unchanged output without it, still
  idempotent; compose gives phei the optional `env_file`; `.gitignore` has both files.
- Broker: the endpoint with a fake phei (drivers + me), phei off, phei unreachable.
- UI: running channels listed with internal/external marks; how-to cards only for drivers
  not running.
