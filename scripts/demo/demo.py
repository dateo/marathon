#!/usr/bin/env python3
"""Feed a test session-broker with neutral demo data for screenshots.

Plays everything a real stack would send: the relay of four agents and one
local-model agent (activity, usage and MCP reports, and answers to deliveries
such as transcripts for the Chat page), their Claude Code hooks (permission
prompt, question, finished turns), the stack MCP server (a reported run, an
ask_user question) and the host worker (container status, session list, the
stack MCP list). It also answers as phei (teams, channels) and as the vLLM
model server (its model list) on --fake, where start.sh points the broker.

All data is fictional: a shop project with the repositories shop-web, shop-api
and shop-infra, worked on by alice@example.org and bob@example.org.

Python 3 standard library only. Runs until killed (Ctrl-C). Never point it at a
real stack: it uses the test broker's tokens and ports (see start.sh).
"""

import argparse
import base64
import datetime
import hashlib
import hmac
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import random
import re
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid
import zlib
import struct

# ---- connection --------------------------------------------------------------------------

P = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
P.add_argument("--hook", default="http://127.0.0.1:18790", help="hook listener of the test broker")
P.add_argument("--ui", default="http://127.0.0.1:18791", help="UI listener of the test broker")
P.add_argument("--hook-secret", default="hooktest", help="the test broker's BROKER_HOOK_SECRET (each agent's token comes from it)")
P.add_argument("--ui-token", default="uitest-0123456789abcdef")
P.add_argument("--fake", default="127.0.0.1:18792", help="address to answer on as phei and as vLLM")
ARGS = P.parse_args()

NOW = int(time.time())
LOCK = threading.Lock()


def log(msg):
    print("demo: %s" % msg, file=sys.stderr, flush=True)


def http(method, url, token, body=None, headers=None, timeout=30):
    """One request; returns (status, parsed JSON or text or None, response headers)."""
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(url, data=data, method=method)
    req.add_header("Authorization", "Bearer " + token)
    if data is not None:
        req.add_header("Content-Type", "application/json")
    for k, v in (headers or {}).items():
        req.add_header(k, v)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw = resp.read().decode("utf-8", "replace")
            status, hdrs = resp.status, resp.headers
    except urllib.error.HTTPError as e:
        raw, status, hdrs = e.read().decode("utf-8", "replace"), e.code, e.headers
    if not raw:
        return status, None, hdrs
    try:
        return status, json.loads(raw), hdrs
    except ValueError:
        return status, raw, hdrs


def hook_token(agent):
    """agent's token for the hook listener, as scripts/agents-config.py makes it."""
    mac = hmac.new(ARGS.hook_secret.encode(), ("marathon-hook:" + agent).encode(), hashlib.sha256).hexdigest()
    return "%s.%s" % (agent, mac)


def hook_post(path, body, headers=None, timeout=30, agent=None):
    agent = agent or (headers or {}).get("X-Agent") or (body or {}).get("agent") or "claude-1"
    return http("POST", ARGS.hook + path, hook_token(agent), body, headers, timeout)


def ts(seconds_ago):
    t = datetime.datetime.fromtimestamp(NOW - seconds_ago, datetime.timezone.utc)
    return t.strftime("%Y-%m-%dT%H:%M:%S.000Z")


def iso(epoch):
    return datetime.datetime.fromtimestamp(epoch, datetime.timezone.utc).isoformat().replace("+00:00", "Z")


# ---- the demo world ----------------------------------------------------------------------------

REPOS = "/home/dev/src/repos/"
AGENTS = {
    "claude-1": {"email": "alice@example.org", "organization": "Example Shop"},
    "claude-2": {"email": "alice@example.org", "organization": "Example Shop"},
    "claude-3": {"email": "bob@example.org", "organization": "Example Shop"},
    "claude-4": {"email": "bob@example.org", "organization": "Example Shop"},
}
# A local-model agent (LLM_TOKEN_LOCAL_1 in start.sh): no Claude account, so no usage.
LOCAL_AGENTS = {"claude-local-1": {}}
LOCAL_MODELS = [{"id": "qwen3-coder-30b", "max_model_len": 32768}, {"id": "gpt-oss-20b", "max_model_len": 32768}]
OPUS, SONNET, HAIKU = "claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5"


def sid(n):
    return str(uuid.uuid5(uuid.NAMESPACE_URL, "https://shop.example.org/demo-session/%d" % n))


def branch(title):
    words = [w for w in title.lower().replace(".", "-").split() if w not in ("for", "the", "of")]
    return "feature/" + "-".join(words[:2])


# The message a finished turn ended with; the Chat page and the inbox show the same text.
PAGINATION_DONE = """Cursor pagination is in for `GET /orders`, and the old `page` parameter keeps working for one more release.

| Request | Before | After |
|---|---|---|
| `?page=40` | 410 ms | 405 ms |
| `?cursor=…` | — | 12 ms |
| first page | 88 ms | 14 ms |

The cursor is the last order's `(created_at, id)`, base64-encoded:

```go
type Cursor struct {
	CreatedAt time.Time `json:"t"`
	ID        int64     `json:"id"`
}
```

## How a page is read

```mermaid
sequenceDiagram
    Client->>API: GET /orders?cursor=c
    API->>DB: rows after (t, id), limit 50
    DB-->>API: 50 orders
    API-->>Client: orders and the next cursor
```

All 218 integration tests pass.

Still open:
- Remove `page` in 3.3 or keep it until 4.0? [3.3 | 4.0]
- Shall I add the cursor to the OpenAPI spec now? [yes | no]"""

RELEASE_DONE = """Release notes 3.2 are drafted in `CHANGELOG.md`: 7 features, 12 fixes, and the new **guest checkout**.

Still open:
- Tag v3.2.0 now, or wait for the staging rollout? [tag v3.2.0 now | wait for staging]
- Keep the migration notes in the changelog? [yes | no]
- Which date should the announcement on shop.example.org carry?"""

BADGE_DONE = """Fixed the cart badge: totals are rounded to two decimals in every locale now, and the badge no longer jumps when an item is removed. All 64 unit tests pass."""

SEARCH_DONE = """The product search index is rebuilt: 18,240 products, 2.1 s per 1,000. Synonyms for sizes (`XL`, `extra large`) are in `search/synonyms.txt`."""

# Sessions by agent. status: busy | idle. Extra keys drive the inbox.
SESSIONS = [
    # claude-1 (alice)
    dict(agent="claude-1", n=11, pane="%1", win="code:1", cwd="shop-api", title="Checkout payment retries", status="busy",
         tool=("Bash", "Run the checkout integration tests"), model=OPUS, context=148_000, ago=8, prompts=21,
         step="Retry declined cards with backoff"),
    dict(agent="claude-1", n=12, pane="%2", win="code:2", cwd="shop-api", title="Cursor pagination for orders", status="idle",
         done=PAGINATION_DONE, model=OPUS, context=96_000, ago=190, prompts=14),
    dict(agent="claude-1", n=13, pane="%3", win="code:3", cwd="shop-web", title="Product search ranking", status="busy",
         tool=None, model=OPUS, context=61_000, ago=3, prompts=9),
    # claude-2 (alice)
    dict(agent="claude-2", n=21, pane="%1", win="code:1", cwd="shop-api", title="Invoice PDF export", status="busy",
         tool=("Bash", "Run the invoice table migration on staging"), model=OPUS, context=72_000, ago=40, prompts=11,
         permission={"command": "make migrate-invoices ENV=staging", "description": "Run the invoice table migration on staging"}),
    dict(agent="claude-2", n=22, pane="%2", win="code:2", cwd="shop-web", title="Release notes 3.2", status="idle",
         done=RELEASE_DONE, model=SONNET, context=41_000, ago=260, prompts=6),
    dict(agent="claude-2", n=23, pane="%3", win="code:3", cwd="shop-web", title="Cart badge rounding", status="idle",
         done=BADGE_DONE, model=OPUS, context=33_000, ago=75, prompts=4),
    # claude-3 (bob)
    dict(agent="claude-3", n=31, pane="%1", win="code:1", cwd="shop-infra", title="Product image CDN", status="busy",
         tool=("AskUserQuestion", ""), model=OPUS, context=54_000, ago=30, prompts=8, question=True),
    dict(agent="claude-3", n=32, pane="%2", win="code:2", cwd="shop-infra", title="Staging database rollout", status="idle",
         model=OPUS, context=88_000, ago=540, prompts=17, interrupted=True),
    dict(agent="claude-3", n=33, pane="%3", win="code:3", cwd="shop-api", title="Cart service caching", status="busy",
         tool=("Edit", "cart/cache.go"), model=OPUS, context=119_000, ago=5, prompts=12,
         step="Invalidate the cache when the cart changes"),
    # claude-4 (bob)
    dict(agent="claude-4", n=0, pane="%1", win="code:1", cwd="shop-web", title="", status="idle",
         model="", context=0, ago=20, prompts=0, dialog=True),
    dict(agent="claude-4", n=42, pane="%2", win="code:2", cwd="shop-web", title="Checkout accessibility audit", status="busy",
         tool=("mcp__playwright__browser_click", "Place order"), model=OPUS, context=102_000, ago=12, prompts=10,
         step="Label the address form fields"),
    dict(agent="claude-4", n=43, pane="%3", win="code:3", cwd="shop-api", title="Search index rebuild", status="idle",
         done=SEARCH_DONE, model=HAIKU, context=24_000, ago=1500, prompts=3, quiet=True),
    # claude-local-1: on the local model, on data that stays in-house
    dict(agent="claude-local-1", n=51, pane="%1", win="code:1", cwd="local/sales-q3", title="Quarterly sales summary",
         status="busy", tool=("Read", "sales-q3.csv"), model="qwen3-coder-30b", context=21_000, ago=15, prompts=3,
         step="Sum the revenue per region"),
]
for i, s in enumerate(SESSIONS):
    s["id"] = sid(s["n"]) if s["n"] else ""
    s["pid"] = 4100 + i * 7
    s["proc"] = "%d:%d" % (s["pid"], 880000 + i * 131)
    s["cwd"] = ("/home/dev/src/" if s["agent"] in LOCAL_AGENTS else REPOS) + s["cwd"]  # local agents see only ~/src/local
    s["since"] = NOW - s["ago"]
    s["started"] = NOW - s["ago"] - 3600 - i * 600

# Sessions that ended: only on the Sessions page and in the usage.
ENDED = [
    dict(agent="claude-1", n=14, cwd="shop-web", title="Product image lazy loading", hours=26, prompts=12, model=OPUS),
    dict(agent="claude-2", n=24, cwd="shop-api", title="Coupon code validation", hours=49, prompts=19, model=OPUS),
    dict(agent="claude-3", n=34, cwd="shop-infra", title="Backup restore drill", hours=72, prompts=7, model=SONNET),
    dict(agent="claude-4", n=44, cwd="shop-web", title="Wishlist sharing links", hours=97, prompts=15, model=OPUS),
]
for e in ENDED:
    e["id"], e["cwd"] = sid(e["n"]), REPOS + e["cwd"]


def since(s):
    """A working session (or one at a startup question) is active right now; an idle one since its turn ended."""
    return int(time.time()) - s["ago"] if s["status"] == "busy" or not s["id"] else s["since"]


def headers_of(s):
    return {"X-Agent": s["agent"], "X-Tmux-Pane": s["pane"], "X-Claude-Proc": s["proc"]}


# ---- conversations (Chat page) -----------------------------------------------------------------

def png(width, height, rects):
    """A PNG of filled rectangles ((x, y, w, h, (r, g, b)), later ones on top) on white."""
    rows = [bytearray(b"\xff" * (width * 3)) for _ in range(height)]
    for x, y, w, h, (r, g, b) in rects:
        for yy in range(max(0, y), min(height, y + h)):
            rows[yy][max(0, x) * 3:min(width, x + w) * 3] = bytes((r, g, b)) * (min(width, x + w) - max(0, x))
    raw = b"".join(b"\x00" + bytes(row) for row in rows)
    chunk = lambda kind, data: struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data) & 0xFFFFFFFF)
    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", width, height, 8, 2, 0, 0, 0))
            + chunk(b"IDAT", zlib.compress(raw, 9)) + chunk(b"IEND", b""))


def checkout_shot(fixed):
    """A made-up screenshot of the shop's checkout form: before the fix its
    fields have no labels (outlined red), after it they do."""
    ink, line, red, blue, bar = (31, 41, 55), (209, 213, 219), (220, 38, 38), (37, 99, 235), (243, 244, 246)
    rects = [(0, 0, 800, 48, ink), (24, 16, 120, 16, (255, 255, 255)), (40, 80, 260, 22, ink), (40, 112, 380, 10, line)]
    for i in range(3):
        y = 150 + i * 78
        if fixed:
            rects.append((40, y, 140 + i * 20, 12, (75, 85, 99)))
        edge = line if fixed else red
        rects += [(40, y + 20, 420, 40, edge), (42, y + 22, 416, 36, (255, 255, 255)), (52, y + 34, 160, 10, bar)]
    rects += [(40, 400, 180, 44, blue), (78, 417, 104, 10, (255, 255, 255)), (520, 80, 240, 300, bar), (540, 104, 160, 12, ink)]
    rects += [(540, 140 + i * 36, 200, 10, line) for i in range(5)]
    return base64.b64encode(png(800, 480, rects)).decode()


IMAGES = {}  # demo image reference -> (type, base64), made on first use


def demo_image(ref):
    if not IMAGES:
        IMAGES["42/4/1"] = ("image/png", checkout_shot(False))
        IMAGES["42/9/1"] = ("image/png", checkout_shot(True))
    kind, data = IMAGES.get(ref, (None, None))
    return {"type": kind, "data": data} if data else None


def steps_for(s):
    """Tool calls of a session's last turn: (name, input, result text[, more of the result])."""
    repo = s["cwd"].rsplit("/", 1)[-1]
    if s["n"] == 42:
        url = "http://claude-4:5173/checkout"
        page = {"page": {"url": url, "title": "Checkout · Shop"}}
        state = "### Page state\n- Page URL: %s\n- Page Title: Checkout · Shop" % url
        return [
            ("mcp__playwright__browser_navigate", {"url": url}, state, page),
            ("mcp__playwright__browser_take_screenshot", {}, "Took the viewport screenshot.\n" + state,
             {**page, "images": [{"ref": "42/4/1", "type": "image/png", "bytes": 9000}]}),
            ("Edit", {"file_path": s["cwd"] + "/src/checkout/AddressForm.tsx", "old_string": "<input name=\"street\"",
                      "new_string": "<label htmlFor=\"street\">Street</label>\n<input id=\"street\" name=\"street\""}, "ok"),
            ("mcp__playwright__browser_navigate", {"url": url}, state, page),
            ("mcp__playwright__browser_take_screenshot", {}, "Took the viewport screenshot.\n" + state,
             {**page, "images": [{"ref": "42/9/1", "type": "image/png", "bytes": 9000}]}),
            ("mcp__playwright__browser_click", {"element": "Place order button", "ref": "e52"}, None),
        ]
    if s["n"] == 12:
        return [
            ("Read", {"file_path": s["cwd"] + "/orders/handler.go"}, "212 lines"),
            ("Grep", {"pattern": "OFFSET", "path": s["cwd"]}, "orders/store.go:88\norders/export.go:41"),
            ("Edit", {"file_path": s["cwd"] + "/orders/store.go", "old_string": "LIMIT $1 OFFSET $2",
                      "new_string": "WHERE (created_at, id) < ($2, $3) ORDER BY created_at DESC, id DESC LIMIT $1"}, "ok"),
            ("Edit", {"file_path": s["cwd"] + "/orders/handler.go", "old_string": "page := q.Get(\"page\")",
                      "new_string": "cursor, err := parseCursor(q.Get(\"cursor\"))"}, "ok"),
            ("Bash", {"command": "go test ./orders/... -run Integration", "description": "Run the integration tests"},
             "ok  \tshop-api/orders\t6.214s\n218 passed"),
        ]
    if s["n"] == 22:  # release notes: merged pull requests, a checklist issue, a new pull request
        gh = {"owner": "example-shop", "repo": "shop-web"}
        board = "https://gitlab.example.org/shop/backlog/-/issues/87"
        return [
            ("mcp__github__list_pull_requests", {**gh, "state": "closed", "base": "main"},
             '[{"number":412,"title":"Wishlist sharing links"},{"number":418,"title":"Cart badge rounding"}]'),
            ("mcp__github__pull_request_read", {"method": "get", **gh, "pullNumber": 412},
             '{"html_url":"https://github.com/example-shop/shop-web/pull/412","title":"Wishlist sharing links","merged":true}'),
            ("mcp__github__pull_request_read", {"method": "get", **gh, "pullNumber": 418},
             '{"html_url":"https://github.com/example-shop/shop-web/pull/418","title":"Cart badge rounding","merged":true}'),
            ("mcp__gitlab__get_issue", {"project_id": "shop/backlog", "issue_iid": 87},
             '{"iid":87,"title":"Release 3.2 checklist","web_url":"%s"}' % board),
            ("Edit", {"file_path": s["cwd"] + "/CHANGELOG.md", "old_string": "## Unreleased",
                      "new_string": "## 3.2.0\n\n- Share your wishlist with a link (#412)\n- Cart totals round to cents (#418)"}, "ok"),
            ("mcp__github__create_pull_request", {**gh, "head": "release-notes-3.2", "base": "main", "title": "Release notes for 3.2"},
             '{"html_url":"https://github.com/example-shop/shop-web/pull/421","title":"Release notes for 3.2"}'),
            ("mcp__gitlab__create_issue_note", {"project_id": "shop/backlog", "issue_iid": 87, "body": "Release notes: #421"},
             '{"id":5521,"noteable_iid":87}'),
        ]
    if s.get("tool") and s["tool"][0] == "Bash":
        return [("Read", {"file_path": s["cwd"] + "/Makefile"}, "96 lines"),
                ("Bash", {"command": "docker compose up -d postgres redis", "description": "Start the test databases"},
                 " Container shop-api-postgres-1  Started\n Container shop-api-redis-1  Started"),
                ("Bash", {"command": "make test", "description": s["tool"][1]}, None)]
    if s.get("tool") and s["tool"][0] == "Edit":
        return [("Read", {"file_path": s["cwd"] + "/cart/cache.go"}, "140 lines"),
                ("Edit", {"file_path": s["cwd"] + "/cart/cache.go", "old_string": "ttl := time.Minute",
                          "new_string": "ttl := 5 * time.Minute"}, None)]
    return [("Glob", {"pattern": "**/*.go", "path": s["cwd"]}, "48 files"),
            ("Read", {"file_path": s["cwd"] + "/README.md"}, "64 lines"),
            ("Bash", {"command": "git -C %s status --short" % s["cwd"], "description": "Check the working tree of " + repo}, "M go.mod")]


def prompt_of(s):
    prompts = {
        11: "Retry failed card payments in checkout up to three times with backoff, and log each attempt.",
        12: "Add cursor pagination to GET /orders and keep the old page parameter working for a release.",
        13: "Rank exact product name matches above description matches in the product search.",
        21: "Export invoices as PDF and add the new columns with a migration.",
        22: "Draft the release notes for shop-web 3.2 from the merged pull requests.",
        23: "The cart badge shows 3.0000001 for some totals. Fix the rounding.",
        31: "Serve the product images from a CDN and pre-generate the common sizes.",
        32: "Roll out the new database version to staging and watch the replication lag.",
        33: "Cache the cart totals per session to cut the database load.",
        42: "Audit the checkout pages for accessibility with the browser and fix what you find.",
        43: "Rebuild the product search index and add synonyms for clothing sizes.",
        51: "Summarise the Q3 sales per region from sales-q3.csv: totals and the change to Q2.",
        14: "Lazy-load the product images below the fold.",
        24: "Validate coupon codes on the server and show why a code was rejected.",
        34: "Run a backup restore drill for the shop database on staging.",
        44: "Let customers share their wishlist with a link.",
    }
    return prompts.get(s["n"], "Continue.")


def conversation(s):
    """The session's transcript as the relay would send it (agents/inbox-relay.py)."""
    entries, t = [], 900
    entries.append({"id": "u-%s-0" % s["id"], "kind": "user", "ts": ts(t + 600),
                    "text": "Read the README of this repository and tell me how the tests run."})
    entries.append({"id": "a-%s-0" % s["id"], "kind": "text", "ts": ts(t + 560), "model": s.get("model") or OPUS,
                    "usage": {"in": 18_400, "out": 410},
                    "text": "The tests run with `make test` (unit) and `make test-integration` (needs the local database from `compose.yaml`)."})
    entries.append({"id": "u-%s-1" % s["id"], "kind": "user", "ts": ts(t), "text": prompt_of(s)})
    for i, step in enumerate(steps_for(s)):
        name, inp, result = step[:3]
        extra = step[3] if len(step) > 3 else {}
        tid = "toolu_demo_%s_%d" % (s["n"], i)
        title = {"Read": "Read " + inp.get("file_path", "").rsplit("/", 1)[-1],
                 "Edit": "Edited " + inp.get("file_path", "").rsplit("/", 1)[-1],
                 "Grep": "Searched the code for " + inp.get("pattern", ""),
                 "Glob": "Listed files " + inp.get("pattern", ""),
                 "Bash": inp.get("description") or "Ran a command"}.get(name, "Used " + name)
        if name.startswith("mcp__"):  # as the relay words it (step_title)
            title = {"browser_navigate": "Opened " + inp.get("url", ""), "browser_take_screenshot": "Took a screenshot",
                     "browser_click": "Clicked " + inp.get("element", "")}.get(name.split("__")[-1], "Used " + name)
        e = {"id": tid, "kind": "tool", "ts": ts(t - 30 * (i + 1)), "name": name, "title": title,
             "detail": json.dumps(inp, ensure_ascii=False)}
        if i == 0:
            e["model"], e["usage"] = s.get("model") or OPUS, {"in": 42_000 + s["n"] * 100, "out": 1_200}
        entries.append(e)
        if result is not None:
            entries.append({"id": "r-%s" % tid, "kind": "result", "ts": ts(t - 30 * (i + 1) + 5), "tool": tid,
                            "error": False, "text": result, "lines": result.count("\n") + 1, **extra})
    if s.get("done"):
        entries.append({"id": "a-%s-9" % s["id"], "kind": "text", "ts": ts(s["ago"]), "model": s.get("model") or OPUS,
                        "usage": {"in": 96_000, "out": 2_400}, "text": s["done"]})
    elif s.get("interrupted"):
        entries.append({"id": "a-%s-9" % s["id"], "kind": "text", "ts": ts(s["ago"] + 60), "model": OPUS,
                        "usage": {"in": 88_000, "out": 900},
                        "text": "The rollout runs in the background; I will check the replication lag when it finishes."})
    return entries


def transcript(session_id, cursor):
    s = next((x for x in SESSIONS + ENDED if x["id"] == session_id), None)
    entries = conversation(s) if s else []
    size = len(json.dumps(entries)) + 1
    if cursor and cursor <= size:
        return {"session": session_id, "cursor": size, "size": size, "entries": [], "reset": False, "more": False}
    return {"session": session_id, "cursor": size, "size": size, "entries": entries, "reset": cursor > size, "more": False}


# ---- relay: activity, usage, MCP ---------------------------------------------------------------

INTERRUPTED = [{"task": "b7k2m9qx", "toolUseId": "toolu_demo_32_9", "summary": "Background command was stopped",
                "description": "Wait for the staging rollout to finish", "output": "/tmp/claude/tasks/b7k2m9qx.output"}]
DIALOG = {"text": "New MCP server found in .mcp.json: shop-catalog\n\nMCP servers may execute code or access system resources. "
                  "All tool calls require approval.",
          "options": ["Use this and all future MCP servers in this project", "Use this MCP server",
                      "Continue without using this MCP server"], "selected": 0, "kind": "other"}


def activity(agent):
    out = []
    for s in SESSIONS:
        if s["agent"] != agent:
            continue
        tool = None
        if s.get("tool"):
            tool = {"name": s["tool"][0], "detail": s["tool"][1]}
            if s["tool"][0] == "AskUserQuestion":
                tool = {"name": "AskUserQuestion", "detail": "Which CDN should serve the product images?"}
        out.append({
            "sessionId": s["id"], "pid": s["pid"], "pane": s["pane"], "proc": s["proc"], "window": s["win"],
            "cwd": s["cwd"], "title": s["title"], "prompt": prompt_of(s) if s["id"] else "",
            "status": s["status"], "step": s.get("step", ""), "since": since(s), "started": s["started"], "tool": tool,
            "text": (s.get("done") or "").split("\n")[0][:200], "model": s["model"], "context": s["context"],
            "new": not s["id"], "shells": 0,
            "interrupted": INTERRUPTED if s.get("interrupted") else [],
            "dialog": DIALOG if s.get("dialog") else None,
        })
    identity = AGENTS.get(agent) or LOCAL_AGENTS.get(agent) or {}
    local = agent in LOCAL_AGENTS
    features = ["interrupt", "mcp", "dialog", "rename", "team", "spawn", "start-options", "uploads"]
    if not local and agent != "claude-4":  # claude-4's relay is older: it cannot add older artifacts
        features.append("artifacts")
    return {"agent": agent, "identity": identity, "features": features,
            "sessions": out,
            # New session's folder suggestions
            "repos": ["/home/dev/src/local/notes"] if local else [REPOS + r for r in ("shop-api", "shop-infra", "shop-web")]}


ART_PAGE = """<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><title>%s</title>
<link rel="stylesheet" href="%s"></head><body style="font:16px Arial,Helvetica,sans-serif;margin:2rem;color:#1d2433">
<h1>%s</h1>%s</body></html>"""
ART_SLUGS = {k: "%08x-5a1e-4d2b-9c3f-%012x" % (0xa17ef000 + i, i) for i, k in enumerate(("roadmap", "checkout", "cdn", "notes"))}


def art_url(slug):
    return "https://claude.ai/artifact/" + slug


def art_event(n, tool, inp, result, minutes_ago, files=None):
    e = {"id": "demo-art-%d" % n, "tool": tool, "session": sid(1), "ts": ts(minutes_ago * 60), "input": inp,
         "result": json.dumps(result) if isinstance(result, dict) else result}
    if files:
        e["files"] = files
    return e


def artifact_reports():
    """What the relays of alice's and bob's agents saw of claude.ai artifacts."""
    roadmap, checkout, cdn, notes = (ART_SLUGS[k] for k in ("roadmap", "checkout", "cdn", "notes"))
    rows = "".join("<tr><td>%s</td><td>%s</td><td>%s</td></tr>" % r for r in (
        ("Q1", "Checkout retries", "done"), ("Q2", "Image CDN", "in progress"), ("Q3", "Search v2", "planned")))
    css = "table{border-collapse:collapse}td{border:1px solid #ccd3e0;padding:.4rem .8rem}h1{color:#1f5fbf}"
    alice = [
        art_event(1, "publish_files", {"title": "Shop roadmap 2027", "files": [{"as": "index.html"}, {"as": "site.css"}]},
                  {"slug": roadmap, "version": "v1", "url": art_url(roadmap), "read": "owner"}, 180,
                  files=[{"as": "index.html", "data": base64.b64encode((ART_PAGE % ("Shop roadmap 2027", "site.css", "Shop roadmap 2027",
                          "<table>%s</table>" % rows)).encode()).decode()},
                         {"as": "site.css", "data": base64.b64encode(css.encode()).decode()}]),
        art_event(2, "edit_version", {"slug": roadmap, "base_version": "v1", "edits": [{"old_text": "in progress", "new_text": "rolling out"}]},
                  {"slug": roadmap, "version": "v2", "url": art_url(roadmap)}, 40),
        art_event(3, "publish_version", {"title": "Checkout funnel, November", "content": ART_PAGE % (
            "Checkout funnel", "", "Checkout funnel, November",
            "<p>Cart → payment: <b>71 %</b> (+4). Payment → order: <b>93 %</b>.</p><p>Retries saved 212 orders.</p>")},
                  {"slug": checkout, "version": "v1", "url": art_url(checkout), "read": "owner"}, 95),
        # Changed since on claude.ai: the copy is outdated until an agent reads it again.
        art_event(6, "get_artifact", {"slug": checkout}, {"slug": checkout, "version": "v2", "url": art_url(checkout), "read": "owner"}, 15),
    ]
    bob = [
        art_event(4, "publish_version", {"title": "CDN comparison", "content": ART_PAGE % (
            "CDN comparison", "", "CDN comparison for product images",
            "<ul><li>Bunny: cheapest, EU edge</li><li>Fastly: image optimizer, highest price</li><li>Cloudflare: Polish, R2 egress free</li></ul>")},
                  {"slug": cdn, "version": "v3", "url": art_url(cdn), "read": "owner"}, 25),
        # Listed, never read: marathon knows only its title and link.
        art_event(5, "list_artifacts", {}, '{"artifacts":[{"slug":"%s","title":"Team notes","version":"v7","rel":"mine",'
                  '"updated_at":"%s","url":"%s"}]}' % (notes, ts(600), art_url(notes)), 10),
    ]
    return [("claude-1", "alice@example.org", alice), ("claude-3", "bob@example.org", bob)]


def usage(agent):
    """35 days of tokens per hour, model and session, as the relay reports them."""
    rnd = random.Random("usage-" + agent)
    own = [s for s in SESSIONS + ENDED if s["agent"] == agent and s["id"]]
    rows, meta = [], {}
    hour_now = NOW // 3600 * 3600
    weight = {"claude-1": 1.0, "claude-2": 0.55, "claude-3": 0.8, "claude-4": 0.45}[agent]
    for day in range(30, -1, -1):
        when = datetime.datetime.fromtimestamp(hour_now - day * 86400)
        if when.weekday() >= 5 and rnd.random() < 0.8:
            continue  # quiet weekends
        if rnd.random() < 0.15:
            continue
        for h in rnd.sample(range(8, 19), rnd.randint(2, 6)):
            hour = (hour_now - day * 86400) // 86400 * 86400 + h * 3600
            if hour > hour_now:
                continue
            s = rnd.choice(own)
            model = s.get("model") or OPUS
            if rnd.random() < 0.18:
                model = SONNET
            elif rnd.random() < 0.12:
                model = HAIKU
            n = rnd.randint(8, 40)
            out = int(rnd.randint(2_000, 14_000) * weight)
            cr = int(n * rnd.randint(40_000, 110_000) * weight)
            cw = int(rnd.randint(8_000, 60_000) * weight)
            rows.append([hour, model, s["id"], rnd.randint(200, 3_000), out, cw, 0, cr, n])
            meta[s["id"]] = {"title": s["title"], "cwd": s["cwd"]}
            if demo_task(s["id"]):
                meta[s["id"]]["task"] = demo_task(s["id"])
    resets5 = iso(NOW + 2 * 3600 + 900)
    resets7 = iso(NOW + 3 * 86400 + 5 * 3600)
    limits = {
        "claude-1": {"five_hour": 46.0, "seven_day": 31.0},
        "claude-2": {"five_hour": 46.0, "seven_day": 31.0},
        "claude-3": {"five_hour": 72.0, "seven_day": 54.0},
        "claude-4": {"five_hour": 72.0, "seven_day": 54.0},
    }[agent]
    return {"agent": agent, "identity": AGENTS[agent], "generated": NOW, "rows": rows, "sessions": meta,
            "plan": {"subscriptionType": "max", "rateLimitTier": "default_claude_max_5x"},
            "limits": {k: {"utilization": v, "resets_at": resets5 if k == "five_hour" else resets7} for k, v in limits.items()},
            "limitsError": "", "limitsAt": int(time.time()) - 25}


def stack_mcp():
    auth = {"Authorization": "Bearer ${MCP_GATEWAY_KEY}"}
    return [
        {"name": "phei", "description": "phei: ask_user, await_answer, notify_* (its questions show in the stack inbox)", "enabled": True,
         "config": {"type": "http", "url": "http://phei:7777/mcp", "headers": {"Authorization": "Bearer ${PHEI_TOKEN}"}}},
        {"name": "gitlab", "description": "GitLab (service gitlab-mcp)", "enabled": True,
         "config": {"type": "http", "url": "http://gitlab-mcp:8000/mcp", "headers": auth}},
        {"name": "github", "description": "GitHub (service github-mcp; token in .env, not in the agents)", "enabled": True,
         "config": {"type": "http", "url": "http://github-mcp:8000/mcp", "headers": auth}},
        {"name": "sentry", "description": "Self-hosted Sentry (service sentry-mcp)", "enabled": True,
         "config": {"type": "http", "url": "http://sentry-mcp:8000/mcp", "headers": auth}},
        {"name": "sonarqube", "description": "SonarQube (service sonarqube-mcp)", "enabled": True,
         "config": {"type": "http", "url": "http://sonarqube-mcp:8080/mcp", "headers": {"Authorization": "Bearer ${SONARQUBE_TOKEN}"}}},
        {"name": "playwright", "description": "Browser automation, headless Chromium (service playwright-mcp)", "enabled": True,
         "config": {"type": "http", "url": "http://playwright-mcp:8931/mcp"}},
        {"name": "chrome-devtools", "description": "Chrome DevTools, shared headless Chromium (service chrome-devtools-mcp)", "enabled": True,
         "config": {"type": "http", "url": "http://chrome-devtools-mcp:8000/mcp", "headers": auth}},
        {"name": "chrome-devtools-local", "description": "Chrome DevTools with the Chrome inside each agent", "enabled": True,
         "config": {"type": "stdio", "command": "chrome-devtools-mcp", "args": ["--headless", "--isolated", "--chromeArg=--no-sandbox"]}},
    ]


STATE = {"mcp": stack_mcp(), "mcp_hash": "demo-0001", "checked": {}}


def target(cfg):
    if cfg.get("type") == "stdio":
        return " ".join([cfg.get("command", "")] + cfg.get("args", []))
    return cfg.get("url", "")


def mcp_report(agent):
    servers = []
    for m in STATE["mcp"]:
        if not m.get("enabled", True):
            continue
        status, detail = "connected", "Connected"
        if agent == "claude-4" and m["name"] == "sentry":
            status, detail = "failed", "Failed to connect"
        servers.append({"name": m["name"], "target": target(m["config"]), "transport": m["config"]["type"],
                        "status": status, "detail": detail, "source": "stack"})
    if agent == "claude-1":
        servers.append({"name": "docs-search", "target": "https://docs.example.org/mcp", "transport": "http",
                        "status": "needs_auth", "detail": "Needs authentication", "source": "agent"})
    if agent == "claude-3":
        servers.append({"name": "plugin:shop-tools:catalog", "target": "shop-catalog-mcp --stdio", "transport": "stdio",
                        "status": "connected", "detail": "Connected", "source": "plugin"})
    checked = STATE["checked"].get(agent) or int(time.time()) - 40  # as if checked a little while ago
    return {"agent": agent, "checkedAt": checked, "managed": True, "syncError": "", "error": "", "servers": servers}


# ---- host worker: containers, sessions, MCP list -------------------------------------------------

def badge(tone, icon, word):
    return {"tone": tone, "icon": icon, "word": word}


def _sw(off="off", on="on"):
    return {"type": "switch", "choices": [{"value": off}, {"value": on}]}


# .env as stackctl reports it to the Settings page (tui/envreport.go): fields
# as tui/envinput.go describes them; secrets only as set.
DEMO_ENV = [
    {"key": "AGENT_COUNT", "value": "4", "set": True, "input": {"type": "number", "min": 0, "max": 64},
     "description": "Claude agents (claude-1 …)."},
    {"key": "AGENT_DISPLAY_MODE", "value": "email", "set": True, "description": "Tmux/account label.",
     "input": {"type": "choice", "choices": [{"value": "email", "label": "Email address"}, {"value": "localpart", "label": "Email before the @"},
                                             {"value": "organization", "label": "Organization"}, {"value": "manual", "label": "Set by hand"}]}},
    {"key": "DOCKER_FOR_AGENTS", "value": "on", "set": True, "input": _sw(), "description": "Docker for the agents, every pull, build and container confirmed by you."},
    {"key": "DOCKER_GATE_WAIT", "value": "600", "set": True, "input": {"type": "number", "min": 0}, "description": "Seconds the gate waits for your answer."},
    {"key": "SPEECH_TO_TEXT", "value": "off", "set": True, "input": _sw(), "description": "Speech to text in the web UI: its microphone button."},
    {"key": "SPEECH_TO_TEXT_APP", "set": False, "missing": True, "default": "on", "input": _sw(),
     "description": "The iPhone app's microphone: on (default) or off."},
    {"key": "WHISPER_MODEL", "value": "small", "set": True, "description": "The whisper model. A change takes effect with make up.",
     "input": {"type": "choice", "choices": [{"value": "base", "label": "base: fastest, least accurate"}, {"value": "small", "label": "small: about 3 s a message (default)"},
                                             {"value": "medium-q5_0"}, {"value": "large-v3-turbo-q5_0", "label": "large-v3-turbo-q5_0: accurate, about 20 s"},
                                             {"value": "large-v3-turbo-q8_0"}]}},
    {"key": "WHISPER_THREADS", "value": "8", "set": True, "input": {"type": "number", "min": 1, "max": 64}, "description": "CPU threads per transcription."},
    {"key": "BROKER_BIND", "value": "10.8.0.2", "set": True, "description": "The address the web UI listens on.",
     "input": {"type": "choice", "choices": [{"value": "127.0.0.1", "label": "Loopback: this machine only (recommended)"},
                                             {"value": "10.8.0.2", "label": "VPN (wg0)"}, {"value": "0.0.0.0", "label": "All interfaces"}]}},
    {"key": "BROKER_PORT", "value": "8791", "set": True, "input": {"type": "number", "min": 1, "max": 65535}},
    {"key": "BROKER_TOKEN", "secret": True, "set": True, "description": "The inbox token."},
    {"key": "BROKER_OIDC_ONLY", "value": "false", "set": True, "input": _sw("false", "true"), "description": "Sign in with SSO only."},
    {"key": "SENTRY_BASE_URL", "value": "https://sentry.example.org/api/0/", "set": True, "input": {"type": "url"}},
]


def host_report():
    ok_state, ok_img, ok_cfg = badge("ok", "●", "Running"), badge("ok", "✓", "Up to date"), badge("ok", "✓", "In sync")
    created = iso(NOW - 4 * 86400)
    svcs = []
    for a in [*AGENTS, *LOCAL_AGENTS]:
        img = badge("warn", "↑", "Update available") if a == "claude-4" else ok_img
        svcs.append({"name": a, "image": "local/claude-tmux:latest", "agent": True, "buildable": True, "orphan": False,
                     "running": True, "status": "Up 3 hours", "state": ok_state, "imageState": img, "config": ok_cfg,
                     "imageCreated": created})
    for name, image, extra in [
        ("session-broker", "local/session-broker:latest", {}),
        ("phei", "local/phei:latest", {}),
        ("gitlab-mcp", "local/gitlab-mcp:latest", {}),
        ("github-mcp", "local/github-mcp:latest", {}),
        ("sentry-mcp", "local/sentry-mcp:latest", {"config": badge("warn", "≠", "Changed: apply")}),
        ("sonarqube-mcp", "local/sonarqube-mcp:latest", {}),
        ("playwright-mcp", "local/playwright-mcp:latest", {}),
        ("chrome-devtools-mcp", "local/chrome-devtools-mcp:latest", {}),
        ("megalinter", "local/megalinter:latest", {}),
    ]:
        s = {"name": name, "image": image, "agent": False, "buildable": True, "orphan": False, "running": True,
             "status": "Up 3 hours", "state": ok_state, "imageState": ok_img, "config": ok_cfg, "imageCreated": created}
        s.update(extra)
        svcs.append(s)
    return {"host": "demo-host", "mode": "serve", "project": "marathon", "checking": False,
            "checkedAt": iso(NOW - 360), "claude": {"installed": "2.1.330", "latest": "2.1.332", "configured": "latest"},
            "services": svcs, "mcp": {"path": "config/mcp-servers.json", "hash": STATE["mcp_hash"], "servers": STATE["mcp"]},
            "env": {"path": ".env", "rows": DEMO_ENV}}


def host_sessions():
    out = []
    for s in SESSIONS:
        rnd = random.Random(s["proc"])
        live = {"pid": s["pid"], "status": s["status"], "name": "", "tmux": "%s.%s" % (s["win"], s["pane"]), "window": s["win"]}
        if not s["id"]:
            out.append({"agent": s["agent"], "id": "", "project": "", "cwd": s["cwd"], "gitBranch": "", "title": "",
                        "firstPrompt": "", "prompts": 0, "started": s["started"], "lastActivity": since(s), "size": 0,
                        "pending": True, "model": "", "models": {}, "context": 0,
                        "usage": {"input": 0, "output": 0, "cacheWrite": 0, "cacheRead": 0, "messages": 0}, "live": live})
            continue
        o = s["prompts"] * rnd.randint(2_500, 6_000)
        out.append({"agent": s["agent"], "id": s["id"], "project": s["cwd"], "cwd": s["cwd"],
                    "gitBranch": branch(s["title"]), "title": s["title"],
                    "firstPrompt": prompt_of(s), "prompts": s["prompts"], "started": s["started"], "lastActivity": since(s),
                    "size": o * 9, "pending": False, "model": s["model"], "models": {s["model"]: o}, "context": s["context"],
                    "usage": {"input": s["prompts"] * 900, "output": o, "cacheWrite": o * 3, "cacheRead": o * 40,
                              "messages": s["prompts"] * 9}, "live": live})
    for e in ENDED:
        rnd = random.Random(e["id"])
        o = e["prompts"] * rnd.randint(2_500, 6_000)
        last = NOW - e["hours"] * 3600
        out.append({"agent": e["agent"], "id": e["id"], "project": e["cwd"], "cwd": e["cwd"],
                    "gitBranch": branch(e["title"]), "title": e["title"],
                    "firstPrompt": prompt_of(e), "prompts": e["prompts"], "started": last - 5400, "lastActivity": last,
                    "size": o * 9, "pending": False, "model": e["model"], "models": {e["model"]: o}, "context": 0,
                    "usage": {"input": e["prompts"] * 900, "output": o, "cacheWrite": o * 3, "cacheRead": o * 40,
                              "messages": e["prompts"] * 9}, "live": None})
    out.sort(key=lambda x: -x["lastActivity"])
    return {"sessions": out, "errors": {}}


def host_loop():
    """Poll for operations like `stackctl serve` and pretend to run them."""
    while True:
        try:
            st, job, _ = http("GET", ARGS.ui + "/host/next?wait=25&mode=serve", ARGS.ui_token, timeout=40)
            if st != 200 or not isinstance(job, dict):
                continue
            if job.get("action") == "mcp_save" and isinstance(job.get("data"), dict):
                STATE["mcp"] = job["data"].get("servers") or STATE["mcp"]
                STATE["mcp_hash"] = "demo-%04d" % (int(STATE["mcp_hash"][-4:]) + 1)
            jid = job.get("id")
            http("POST", ARGS.ui + "/host/job", ARGS.ui_token,
                 {"id": jid, "state": "running", "labels": ["Demo"], "step": 0, "lines": ["demo: %s %s" % (job.get("action"), job.get("service") or "")]})
            time.sleep(1)
            http("POST", ARGS.ui + "/host/job", ARGS.ui_token, {"id": jid, "state": "done", "step": 1, "lines": ["Done (demo, nothing changed)."]})
            http("POST", ARGS.ui + "/host/report", ARGS.ui_token, host_report())
        except (urllib.error.URLError, OSError, ValueError) as e:
            log("host worker: %s" % e)
            time.sleep(3)


def relay_loop(agent):
    """Answer deliveries like agents/inbox-relay.py: transcripts with data, the rest with ok."""
    while True:
        try:
            st, d, _ = hook_post_get("/relay/next", agent)
            if st != 200 or not isinstance(d, dict):
                continue
            data = None
            if d.get("kind") == "transcript":
                data = transcript(d.get("session", ""), int(d.get("cursor") or 0))
            elif d.get("kind") == "image":
                data = demo_image(d.get("text", ""))
                if data is None:
                    hook_post("/relay/done", {"id": d.get("id"), "ok": False, "error": "no image there", "pane": "", "data": None}, agent=agent)
                    continue
            elif d.get("kind") == "upload":  # saves nothing: answers where the relay would have
                name = re.sub(r"[^\w.+-]+", "_", (d.get("text") or "file").split("/")[-1]).strip("._") or "file"
                data = {"path": "/home/dev/chat-uploads/%s/%s" % (d.get("session", ""), name),
                        "bytes": len(d.get("data") or "") * 3 // 4}
            elif d.get("kind") == "mcp_check":
                STATE["checked"][agent] = int(time.time())
                hook_post("/relay/mcp", mcp_report(agent))
            hook_post("/relay/done", {"id": d.get("id"), "ok": True, "error": "", "pane": d.get("pane") or "", "data": data}, agent=agent)
        except (urllib.error.URLError, OSError, ValueError) as e:
            log("relay %s: %s" % (agent, e))
            time.sleep(3)


def hook_post_get(path, agent):
    return http("GET", ARGS.hook + path, hook_token(agent), timeout=40)


# ---- hooks: blocking requests ------------------------------------------------------------------

def blocking(name, s, body):
    """Keep a blocking hook request open; post it again after it was answered or timed out."""
    def run():
        while True:
            try:
                hook_post("/hook", body, headers_of(s), timeout=None)
                log("%s answered; asking again in 20 s" % name)
            except (urllib.error.URLError, OSError, ValueError) as e:
                log("%s: %s" % (name, e))
            time.sleep(20)
    threading.Thread(target=run, daemon=True).start()


def start_hooks():
    for s in SESSIONS:
        if s.get("permission"):
            blocking("permission", s, {
                "hook_event_name": "PermissionRequest", "session_id": s["id"], "cwd": s["cwd"],
                "tool_name": "Bash", "tool_input": s["permission"],
                "permission_suggestions": [{"type": "addRules", "rules": [{"toolName": "Bash", "ruleContent": "make migrate-invoices:*"}],
                                            "behavior": "allow", "destination": "localSettings"}]})
        if s.get("question"):
            blocking("question", s, {
                "hook_event_name": "PreToolUse", "session_id": s["id"], "cwd": s["cwd"], "tool_name": "AskUserQuestion",
                "tool_input": {"questions": [
                    {"question": "Which CDN should serve the product images?", "header": "CDN", "multiSelect": False,
                     "options": [{"label": "Keep the current CDN", "description": "No change; images stay at img.example.org"},
                                 {"label": "Object store with a cache", "description": "Cheaper; needs a cache rule for /products/*"}]},
                    {"question": "Which image sizes should be pre-generated?", "header": "Sizes", "multiSelect": True,
                     "options": [{"label": "320 px", "description": "Phones, product lists"},
                                 {"label": "640 px", "description": "Tablets, product pages"},
                                 {"label": "1280 px", "description": "Zoom view"}]}]}})


def post_stop(s):
    hook_post("/hook", {"hook_event_name": "Stop", "session_id": s["id"], "cwd": s["cwd"],
                        "last_assistant_message": s["done"]}, headers_of(s))


# ---- stack MCP server: a reported run, an ask_user question ------------------------------------

class MCPClient:
    def __init__(self, agent):
        self.agent, self.session, self.n = agent, "", 0

    def call(self, method, params=None, notify=False):
        body = {"jsonrpc": "2.0", "method": method}
        if params is not None:
            body["params"] = params
        if not notify:
            self.n += 1
            body["id"] = self.n
        hdrs = {"X-Agent": self.agent, "Accept": "application/json, text/event-stream"}
        if self.session:
            hdrs["Mcp-Session-Id"] = self.session
        st, out, rh = hook_post("/mcp", body, hdrs)
        if rh and rh.get("Mcp-Session-Id"):
            self.session = rh.get("Mcp-Session-Id")
        if isinstance(out, str):  # server-sent events: take the last data line
            data = [l[5:].strip() for l in out.splitlines() if l.startswith("data:")]
            out = json.loads(data[-1]) if data else None
        if st >= 400:
            raise OSError("MCP %s: HTTP %d %s" % (method, st, out))
        return out

    def open(self):
        self.call("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                                 "clientInfo": {"name": "marathon-demo", "version": "1.0"}})
        self.call("notifications/initialized", notify=True)
        return self

    def tool(self, name, args):
        out = self.call("tools/call", {"name": name, "arguments": args}) or {}
        res = out.get("result") or {}
        if out.get("error") or res.get("isError"):
            log("MCP %s: %s" % (name, out.get("error") or res.get("content")))
        return res.get("structuredContent") or {}


def start_mcp():
    try:
        c3 = MCPClient("claude-3").open()
        run = c3.tool("notify_start", {"title": "Load test of the checkout API",
                                       "summary": "Five stages up to 400 requests per second against staging."})
        if run.get("run_id"):
            c3.tool("notify_progress", {"run_id": run["run_id"], "message": "Stage 3 of 5: 240 rps, p95 180 ms",
                                        "step": "3/5", "percent": 60})
        c1 = MCPClient("claude-1").open()
        done = c1.tool("notify_start", {"title": "Nightly product feed export"})
        if done.get("run_id"):
            c1.tool("notify_end", {"run_id": done["run_id"], "status": "success", "summary": "18,240 products exported."})
        c4 = MCPClient("claude-4").open()
        c4.tool("ask_user", {"prompt": "Deploy shop-web 3.2 to staging now? The accessibility fixes are in.",
                             "kind": "confirm", "wait_seconds": 0, "urgency": "normal"})
        return [c1, c3, c4]  # keep the sessions referenced
    except (urllib.error.URLError, OSError, ValueError) as e:
        log("stack MCP server: %s (runs and the ask_user question are left out)" % e)
        return []


# ---- main --------------------------------------------------------------------------------------

# ---- phei and vLLM, as the broker sees them -------------------------------------------------

def cc(n):
    return "cc-" + sid(n)


TEAMS = [{
    "team": {"id": "t_5a1e0d0c0ffee001", "name": "shop", "agents": ["claude-1", "claude-2", "claude-3"],
             "leaderAgent": "claude-1", "spawn": {"mode": "ask", "max": 3},
             "members": [{"sessionId": cc(11), "agent": "claude-1", "role": "leader"},
                         {"sessionId": cc(21), "agent": "claude-2", "role": "member"},
                         {"sessionId": cc(33), "agent": "claude-3", "role": "member"}]},
    "peers": [{"sessionId": cc(11), "info": {"state": "working"}, "run": {"title": "Checkout payment retries"}},
              {"sessionId": cc(21), "info": {"state": "waiting"}, "run": {"title": "Invoice PDF export"}},
              {"sessionId": cc(33), "info": {"state": "working"}}],
    "tasks": [{"id": "k_0c0ffee000000001", "title": "Cache the cart totals per session", "status": "assigned",
               "assignee": cc(33), "spawnAgent": "claude-3"},
              {"id": "k_0c0ffee000000002", "title": "Load test the checkout after the retries land", "status": "open"},
              {"id": "k_0c0ffee000000003", "title": "Retry failed card payments once", "status": "done", "attempts": 1, "tier": "small"},
              {"id": "k_0c0ffee000000004", "title": "Move the coupon rules to the pricing service", "status": "failed", "attempts": 2, "tier": "small"},
              {"id": "k_0c0ffee000000007", "title": "Move the coupon rules to the pricing service", "status": "done", "attempts": 1,
               "escalatedFrom": "k_0c0ffee000000004", "updated": iso(NOW - 3600),
               "spec": {"goal": "Coupon rules live in the pricing service; the cart only asks it for the discount.",
                        "scope": ["shop-api/cart", "pricing-service/rules"], "constraints": ["No change to the public cart API"],
                        "doneWhen": "make test in shop-api and pricing-service passes"},
               "report": {"summary": "Moved the 14 coupon rules and replaced the cart's copy with one call to pricing.",
                          "branch": "spawn/shop/k_0c0ffee000000007", "commit": "4e1b9a2",
                          "changed": ["pricing-service/rules/coupons.go (new)", "shop-api/cart/discount.go: calls pricing"],
                          "verified": "make test (shop-api, pricing-service)",
                          "evidence": "ok  shop-api/cart       1.8s\nok  pricing-service/rules 0.6s",
                          "openQuestions": ["Keep the old rules table until the next release?"]}}],
}, {
    "team": {"id": "t_5a1e0d0c0ffee002", "name": "release 3.2", "agents": [],
             "members": [{"sessionId": cc(22), "agent": "claude-2", "role": "leader"},
                         {"sessionId": cc(42), "agent": "claude-4", "role": "member"}]},
    "peers": [{"sessionId": cc(22), "info": {"state": "idle"}, "run": {"title": "Release notes 3.2"}},
              {"sessionId": cc(42), "info": {"state": "working"}, "run": {"title": "Checkout accessibility audit"}}],
    "tasks": [{"id": "k_0c0ffee000000005", "title": "Write the 3.2 release notes", "status": "done", "attempts": 1, "tier": "small"},
              {"id": "k_0c0ffee000000006", "title": "Fix the focus order in the checkout", "status": "done", "attempts": 3, "tier": "large"}],
}]

# The team task each demo session worked on (the relay reports it with the usage):
# most sessions worked on one, some on none.
DEMO_TASKS = ["k_0c0ffee000000001", "k_0c0ffee000000003", "k_0c0ffee000000004",
              "k_0c0ffee000000005", "k_0c0ffee000000006", "k_0c0ffee000000007", ""]


def demo_task(sid):
    return DEMO_TASKS[sum(map(ord, sid)) % len(DEMO_TASKS)]


def conversation_messages():
    """The agents' conversation through phei: the shop team at work, minutes ago."""
    now = datetime.datetime.now(datetime.timezone.utc)

    def at(mins):
        return (now - datetime.timedelta(minutes=mins)).isoformat().replace("+00:00", "Z")
    rows = [  # (minutes ago, kind, from, to, text)
        (42, "task", 11, 33, "Cache the cart totals per session; the checkout recomputes them on every step."),
        (40, "note", 11, 21, "Heads-up: the retry change touches orders/payment.go, which your PDF export reads."),
        (31, "question", 33, 11, "Redis or the in-process LRU for the cart cache? We run 3 replicas."),
        (29, "note", 11, 33, "Redis: the replicas must agree. Keep the TTL at 5 minutes."),
        (18, "result", 21, 11, "Invoice PDF export reads the new payment state; tests pass."),
        (9, "prompt", None, 11, "Merge the retries before lunch, then hand the load test to claude-3."),
        (4, "result", 33, 11, "Cart totals cached in Redis, 40 % fewer queries on checkout."),
        (2, "task", 11, 33, "Load test the checkout after the retries land."),
    ]
    agent = {11: "claude-1", 21: "claude-2", 33: "claude-3"}
    return [{"id": "msg-%d" % i, "kind": k, "text": t, "sessionId": cc(to), "fromSession": cc(fr) if fr else "",
             "fromAgent": agent.get(fr, ""), "created": at(m), "delivered": at(m - 0.2) if m > 2 else None}
            for i, (m, k, fr, to, t) in enumerate(rows)]


def phei_sessions():
    return [{"id": cc(n), "agent": a, "started": "2026-12-03T08:00:00Z", "lastSeen": "2026-12-03T10:00:00Z", "closed": False}
            for n, a in ((11, "claude-1"), (21, "claude-2"), (33, "claude-3"), (22, "claude-2"), (42, "claude-4"))]


CHANNELS = [
    {"name": "inbox", "capabilities": {"buttons": True, "freeText": True, "forms": True, "inbound": True, "secure": True}},
    {"name": "matrix", "capabilities": {"buttons": True, "freeText": True, "threads": True, "editInPlace": True, "inbound": True, "secure": True}},
]


def live_containers(agent):
    """docker-gate's /live/containers: the agents' containers, running first."""
    now = int(time.time())
    rows = [("claude-1", "shop-api-postgres-1", "postgres:17", "running", "Up 8 minutes (healthy)", 480, ["5432/tcp"]),
            ("claude-1", "shop-api-redis-1", "redis:7.4", "running", "Up 8 minutes", 480, ["6379/tcp"]),
            ("claude-1", "", "golang:1.26-alpine", "exited", "Exited (0) 2 hours ago", 7300, []),
            ("claude-2", "invoice-pdf-preview", "local/invoice-pdf:dev", "running", "Up 25 minutes", 1500, ["8080/tcp"])]
    out = []
    for i, (a, name, image, state, status, ago, ports) in enumerate(rows):
        if agent and a != agent:
            continue
        out.append({"id": ("%02x" % (i + 10)) * 32, "name": name, "image": image, "state": state,
                    "status": status, "agent": a, "ports": ports,
                    "created": datetime.datetime.fromtimestamp(now - ago, datetime.timezone.utc).isoformat().replace("+00:00", "Z")})
    return {"containers": out}


LIVE_LOGS = {
    "0a": """PostgreSQL init process complete; ready for start up.

2026-12-03 09:52:10.418 UTC [1] LOG:  starting PostgreSQL 17.2 on x86_64-pc-linux-musl
2026-12-03 09:52:10.419 UTC [1] LOG:  listening on IPv4 address "0.0.0.0", port 5432
2026-12-03 09:52:10.431 UTC [1] LOG:  database system is ready to accept connections
2026-12-03 09:58:41.102 UTC [61] LOG:  connection received: host=172.20.0.5 port=40112
2026-12-03 09:58:41.140 UTC [61] LOG:  statement: CREATE TABLE payment_attempts (...)
2026-12-03 09:59:03.877 UTC [64] ERROR:  duplicate key value violates unique constraint "payment_attempts_pkey"
2026-12-03 09:59:03.877 UTC [64] DETAIL:  Key (order_id, attempt)=(1042, 2) already exists.
2026-12-03 09:59:12.006 UTC [66] LOG:  connection received: host=172.20.0.5 port=40160
""",
    "0b": "1:M 03 Dec 2026 09:52:09.912 * Ready to accept connections tcp\n1:M 03 Dec 2026 09:57:10.004 * 100 changes in 300 seconds. Saving...\n",
    "0c": "ok  \tshop-api/cart\t1.902s\n",
    "0d": "invoice-pdf listening on :8080\nGET /preview/2026-118 200 412ms\n",
}


class Fake(BaseHTTPRequestHandler):
    """phei (teams, channels, an empty inbox) and vLLM (its model list), read-only."""

    def do_GET(self):
        path, _, query = self.path.partition("?")
        q = urllib.parse.parse_qs(query)
        if path == "/live/containers":
            return self.answer(200, live_containers(q.get("agent", [""])[0]))
        if path == "/live/logs":
            cid = q.get("id", [""])[0]
            return self.answer(200, {"text": LIVE_LOGS.get(cid[:2], ""), "running": cid[:2] != "0c"})
        body = {"/api/inbox": {"questions": [], "messages": conversation_messages()}, "/api/sessions": phei_sessions(),
                "/api/drivers": CHANNELS, "/api/me": {"question_mode": "first"},
                "/api/teams": TEAMS, "/v1/models": {"data": LOCAL_MODELS}}.get(path)
        self.answer(200 if body is not None else 404, body if body is not None else {"error": "not in the demo"})

    def do_POST(self):
        self.answer(400, {"error": "the demo does not change teams"})

    do_PATCH = do_DELETE = do_PUT = do_POST

    def answer(self, status, body):
        raw = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def log_message(self, *args):
        pass


def start_fake():
    host, port = ARGS.fake.rsplit(":", 1)
    srv = ThreadingHTTPServer((host, int(port)), Fake)
    threading.Thread(target=srv.serve_forever, daemon=True).start()


def wait_for_broker():
    for _ in range(100):
        try:
            st, _, _ = http("GET", ARGS.hook + "/healthz", "", timeout=2)
            if st == 200:
                return
        except (urllib.error.URLError, OSError):
            pass
        time.sleep(0.2)
    sys.exit("demo: no broker at %s" % ARGS.hook)


def inbox():
    st, out, _ = http("GET", ARGS.ui + "/api/inbox", ARGS.ui_token, timeout=10)
    return (out or {}).get("items", []) if st == 200 and isinstance(out, dict) else []


def report_all():
    for a in AGENTS:
        hook_post("/relay/activity", activity(a))
        hook_post("/relay/mcp", mcp_report(a))
    for a in LOCAL_AGENTS:
        hook_post("/relay/activity", activity(a))
    http("POST", ARGS.ui + "/host/report", ARGS.ui_token, host_report())
    http("POST", ARGS.ui + "/host/sessions", ARGS.ui_token, host_sessions())


def main():
    start_fake()
    wait_for_broker()
    for a in [*AGENTS, *LOCAL_AGENTS]:
        threading.Thread(target=relay_loop, args=(a,), daemon=True).start()
    threading.Thread(target=host_loop, daemon=True).start()
    time.sleep(1)  # relays polled once: finished turns are restored from the transcripts with their age
    report_all()
    for a in AGENTS:
        hook_post("/relay/usage", usage(a))
    for agent, account, events in artifact_reports():
        hook_post("/relay/artifacts", {"agent": agent, "account": account, "events": events})
    time.sleep(1)
    start_hooks()
    keep = start_mcp()
    log("feeding %s (UI %s); Ctrl-C stops" % (ARGS.hook, ARGS.ui))
    posted, tick = {}, 0
    while True:
        time.sleep(4)
        tick += 1
        try:
            report_all() if tick % 5 == 0 else [hook_post("/relay/activity", activity(a)) for a in [*AGENTS, *LOCAL_AGENTS]]
            if tick % 15 == 0:
                for a in AGENTS:
                    hook_post("/relay/usage", usage(a))
            # Finished turns: put back what was answered or dismissed (after 30 s).
            have = {(it.get("sessionId"), it.get("kind")) for it in inbox()}
            for s in SESSIONS:
                # The first 12 s belong to the restore from the transcript (it keeps the turn's age).
                if s.get("done") and not s.get("quiet") and (s["id"], "idle") not in have and tick > 3 \
                        and time.time() - posted.get(s["id"], 0) > 30:
                    post_stop(s)
                    posted[s["id"]] = time.time()
        except (urllib.error.URLError, OSError, ValueError) as e:
            log("report: %s" % e)
    del keep


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        pass
