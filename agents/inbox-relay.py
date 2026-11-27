#!/usr/bin/env python3
"""Carries out what the inbox (stackctl or the web) asks of this agent: pastes
replies into the tmux pane of the Claude session they belong to, and starts new
Claude sessions in new windows of the agent's "code" tmux session. Runs in the
background in every agent (started by agent-entrypoint) and long-polls the
session broker. Installed as /usr/local/bin/stack-inbox-relay.
"""
import datetime
import json
import os
import re
import shlex
import socket
import glob
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request

BASE = os.environ.get("STACK_INBOX_URL", "http://session-broker:8790").rstrip("/")
AGENT = os.environ.get("STACK_AGENT_NAME") or socket.gethostname()
TOKEN = os.environ.get("MCP_GATEWAY_KEY", "")
PANE = re.compile(r"^%\d+$")


def call(method, path, body=None, timeout=40):
    req = urllib.request.Request(BASE + path, method=method,
                                 data=json.dumps(body).encode() if body is not None else None,
                                 headers={"Authorization": "Bearer " + TOKEN, "Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        raw = resp.read()
        return resp.status, (json.loads(raw) if raw.strip() else None)


def tmux(*args, stdin=None):
    try:
        return subprocess.run(["tmux", *args], input=stdin, capture_output=True, text=True, timeout=10)
    except (OSError, subprocess.SubprocessError) as e:
        return subprocess.CompletedProcess(args, 1, "", str(e))


def stat(pid):
    with open("/proc/%d/stat" % pid) as f:
        s = f.read()
    rest = s[s.rindex(")") + 2:].split()
    return int(rest[1]), rest[19]  # ppid, starttime


def alive_claudes():
    """'pid:starttime' of every running interactive Claude process."""
    out = []
    for d in os.listdir("/proc"):
        if not d.isdigit():
            continue
        try:
            exe = os.path.basename(os.readlink("/proc/%s/exe" % d))
            with open("/proc/%s/cmdline" % d, "rb") as f:
                argv0 = os.path.basename(f.read().split(b"\0")[0].decode(errors="replace"))
            if exe in ("claude", "claude.exe") or argv0 == "claude":
                out.append("%s:%s" % (d, stat(int(d))[1]))
        except (OSError, ValueError, IndexError):
            continue
    return out


def owns_pane(proc, pane):
    """True if process 'pid:start' is alive and runs inside tmux pane."""
    try:
        pid, start = proc.split(":")
        pid = int(pid)
        if stat(pid)[1] != start:
            return False
    except (OSError, ValueError, IndexError):
        return False
    r = tmux("display-message", "-p", "-t", pane, "#{pane_pid}")
    if r.returncode != 0 or not r.stdout.strip().isdigit():
        return False
    pane_pid, p = int(r.stdout.strip()), pid
    for _ in range(64):
        if p == pane_pid:
            return True
        if p <= 1:
            return False
        try:
            p = stat(p)[0]
        except (OSError, ValueError, IndexError):
            return False
    return False


def check_pane(pane, proc=""):
    """None if Claude (that process, if given) runs in pane, else why not."""
    if not PANE.match(pane or ""):
        return "invalid pane"
    r = tmux("display-message", "-p", "-t", pane, "#{pane_current_command}")
    if r.returncode != 0:
        return "tmux pane %s is gone" % pane
    # Whether Claude runs there is decided by the process tree, not by the pane's
    # current command: started as "claude …; exec bash -l", Claude shares the pane
    # shell's process group and tmux reports "bash" while Claude is running.
    if proc:
        if not owns_pane(proc, pane):
            return "that Claude session is no longer running in pane %s" % pane
    elif not any(owns_pane(p, pane) for p in alive_claudes()):
        return "pane %s no longer runs Claude (now: %s)" % (pane, r.stdout.strip() or "?")
    return None


def interrupt(pane, proc):
    """Esc, as in the terminal: Claude stops the current turn and waits."""
    err = check_pane(pane, proc)
    if err:
        return err
    r = tmux("send-keys", "-t", pane, "Escape")
    return None if r.returncode == 0 else (r.stderr.strip() or "tmux send-keys failed")


def inject(pane, text, proc=""):
    err = check_pane(pane, proc)
    if err:
        return err
    # Bracketed paste keeps a multi-line reply together as one prompt.
    for args, stdin in ((("load-buffer", "-b", "stack-inbox", "-"), text),
                        (("paste-buffer", "-p", "-d", "-b", "stack-inbox", "-t", pane), None)):
        r = tmux(*args, stdin=stdin)
        if r.returncode != 0:
            return r.stderr.strip() or "tmux failed"
    time.sleep(0.3)
    r = tmux("send-keys", "-t", pane, "Enter")
    return None if r.returncode == 0 else (r.stderr.strip() or "tmux send-keys failed")


def start_session(cwd, prompt, resume=""):
    """New Claude session in a new window of the "code" tmux session; returns (pane, error).
    With resume (a session ID) it continues that conversation, in its own folder."""
    if resume:
        if not UUID.match(resume):
            return None, "invalid session id"
        path = transcript_path(resume)
        if not path:
            return None, "this agent has no session %s" % resume
        cwd = cwd or transcript_cwd(path)
    cwd = cwd or os.getcwd()
    if not os.path.isdir(cwd):
        return None, "the folder %s does not exist in this agent" % cwd
    cmd = "claude" + (" --resume " + resume if resume else "") + (" " + shlex.quote(prompt) if prompt else "") + "; exec bash -l"
    fmt = "#{pane_id}"
    if tmux("has-session", "-t", "code").returncode == 0:
        r = tmux("new-window", "-d", "-P", "-F", fmt, "-t", "code:", "-c", cwd, "-n", "claude", cmd)
    else:
        r = tmux("new-session", "-d", "-P", "-F", fmt, "-s", "code", "-c", cwd, "-n", "claude", cmd)
    if r.returncode != 0:
        return None, r.stderr.strip() or "tmux could not start the window"
    return r.stdout.strip(), None


# ---- activity: what each running Claude session is doing ----------------------------------
# Reported every few seconds for the web inbox's agent view. Transcripts are read
# incrementally (only bytes appended since the last pass), so large histories stay cheap.

CLAUDE_DIR = os.path.join(os.path.expanduser("~"), ".claude")
UUID = re.compile(r"^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
_scan = {}       # transcript path -> incremental parse state
_identity = {"at": 0, "data": {}}


def tool_detail(name, inp):
    inp = inp if isinstance(inp, dict) else {}
    if name == "Bash":
        return inp.get("description") or (inp.get("command") or "")[:90]
    for k in ("file_path", "notebook_path", "path"):
        if inp.get(k):
            return os.path.basename(str(inp[k]).rstrip("/")) or str(inp[k])
    for k in ("pattern", "query", "url", "description", "prompt", "subject"):
        if inp.get(k):
            return str(inp[k])[:90]
    return ""


# A background command that was still running when its Claude process ended (the
# container restarted, the tmux window closed) is gone. On resume Claude Code adds
# a task notification with status "stopped" for it but does not start a turn, so
# the session would look idle although its task is unfinished.
NOTIFY_RE = re.compile(r"<task-notification>(.*?)</task-notification>", re.S)
BG_OUTPUT_RE = re.compile(r"Command running in background with ID: (\S+?)\.? Output is being written to: (\S+)")


def _tag(body, name):
    m = re.search(r"<%s>(.*?)</%s>" % (name, name), body, re.S)
    return m.group(1).strip() if m else ""


def stopped_tasks(text):
    """Background tasks a notification reports as stopped because a session ended."""
    out = []
    for body in NOTIFY_RE.findall(text):
        summary = _tag(body, "summary")
        if _tag(body, "status") in ("stopped", "killed") and re.search(r"previous session|session ended", summary, re.I):
            out.append({"task": _tag(body, "task-id"), "toolUseId": _tag(body, "tool-use-id"), "summary": summary})
    return out


def scan_transcript(path):
    try:
        size = os.path.getsize(path)
    except OSError:
        return None
    s = _scan.get(path)
    if s is None or size < s["off"]:
        s = {"off": 0, "title": "", "prompt": "", "tool": None, "text": "", "last": "", "model": "", "context": 0,
             "bg": {}, "stopped": []}
        _scan[path] = s
    if size == s["off"]:
        return s
    with open(path, "rb") as f:
        f.seek(s["off"])
        data = f.read(size - s["off"])
    end = data.rfind(b"\n") + 1
    s["off"] += end
    for raw in data[:end].splitlines():
        line = raw.decode("utf-8", "replace")
        if '"custom-title"' in line or '"ai-title"' in line:
            try:
                d = json.loads(line)
                s["title"] = d.get("customTitle") or s["title"] if d.get("type") == "custom-title" else (d.get("aiTitle") or s["title"])
            except ValueError:
                pass
            continue
        if '"type":"user"' in line:
            if '"tool_use_id"' in line:
                s["last"] = "tool_result"
                if "Command running in background" in line:
                    try:
                        for b in (json.loads(line).get("message") or {}).get("content") or []:
                            m = BG_OUTPUT_RE.search(_text_of(b.get("content")) if isinstance(b, dict) else "")
                            if m and b.get("tool_use_id") in s["bg"]:
                                s["bg"][b["tool_use_id"]]["output"] = m.group(2).rstrip(".")
                    except (ValueError, AttributeError):
                        pass
                continue
            try:
                d = json.loads(line)
            except ValueError:
                continue
            if d.get("isMeta") or d.get("isSidechain"):
                continue
            c = (d.get("message") or {}).get("content")
            text = c if isinstance(c, str) else next((x.get("text", "") for x in c or [] if isinstance(x, dict) and x.get("type") == "text"), "")
            if text.startswith("<task-notification>"):
                for st in stopped_tasks(text):
                    bg = s["bg"].get(st["toolUseId"]) or {}
                    st.update({"description": bg.get("description", ""), "output": bg.get("output", "")})
                    s["stopped"].append(st)
                continue
            if text and not text.startswith("<"):
                s["stopped"] = []  # a new prompt: whatever was interrupted is the person's call now
                s["last"] = "user"
                s["prompt"] = s["prompt"] or " ".join(text.split())[:160]
            continue
        if '"type":"assistant"' in line:
            try:
                d = json.loads(line)
            except ValueError:
                continue
            if d.get("isSidechain"):
                continue
            msg = d.get("message") or {}
            if msg.get("content"):
                s["stopped"] = []  # Claude took the notification up
            s["model"] = msg.get("model") or s["model"]
            u = msg.get("usage") or {}
            if u:
                s["context"] = (u.get("input_tokens") or 0) + (u.get("cache_read_input_tokens") or 0) + (u.get("cache_creation_input_tokens") or 0)
            for block in msg.get("content") or []:
                if not isinstance(block, dict):
                    continue
                if block.get("type") == "tool_use":
                    inp = block.get("input") if isinstance(block.get("input"), dict) else {}
                    if block.get("name") == "Bash" and inp.get("run_in_background"):
                        if len(s["bg"]) > 200:
                            s["bg"].pop(next(iter(s["bg"])))
                        s["bg"][block.get("id", "")] = {"description": tool_detail("Bash", inp)}
                    s["tool"] = {"name": block.get("name", ""), "detail": tool_detail(block.get("name", ""), block.get("input"))}
                    s["last"] = "assistant_tool"
                elif block.get("type") == "text" and block.get("text", "").strip():
                    s["text"] = " ".join(block["text"].split())[:200]
                    s["last"] = "assistant_text"
    return s


def proc_info(pid):
    with open("/proc/%d/stat" % pid) as f:
        st = f.read()
    rest = st[st.rindex(")") + 2:].split()
    return int(rest[1]), rest[19]


def identity():
    if time.time() - _identity["at"] > 60:
        try:
            out = subprocess.run(["claude-identity", "--json"], capture_output=True, text=True, timeout=10).stdout
            _identity["data"] = {k: v for k, v in json.loads(out).items() if k in ("label", "email", "organization")}
        except (OSError, ValueError, subprocess.SubprocessError):
            pass
        _identity["at"] = time.time()
    return _identity["data"]


def collect_activity():
    registry = {}
    for f in glob.glob(os.path.join(CLAUDE_DIR, "sessions", "*.json")):
        try:
            with open(f) as fh:
                d = json.load(fh)
            registry[int(d["pid"])] = d
        except (OSError, ValueError, KeyError, TypeError):
            continue
    panes = {}
    r = tmux("list-panes", "-a", "-F", "#{pane_pid} #{pane_id} #{session_name}:#{window_index}")
    if r.returncode == 0:
        for line in r.stdout.splitlines():
            parts = line.split()
            if len(parts) == 3 and parts[0].isdigit():
                panes[int(parts[0])] = (parts[1], parts[2])
    # Background Bash commands (run_in_background) are Claude's child shells started
    # from its shell snapshot; an idle session with some left continues on its own.
    shells = {}
    for d in os.listdir("/proc"):
        if not d.isdigit():
            continue
        try:
            with open("/proc/%s/cmdline" % d, "rb") as f:
                if b"/shell-snapshots/" not in f.read():
                    continue
            ppid = proc_info(int(d))[0]
            shells[ppid] = shells.get(ppid, 0) + 1
        except (OSError, ValueError, IndexError):
            continue
    btime = next((int(l.split()[1]) for l in open("/proc/stat") if l.startswith("btime")), 0)
    tick = os.sysconf("SC_CLK_TCK")
    sessions = []
    for d in os.listdir("/proc"):
        if not d.isdigit():
            continue
        pid = int(d)
        try:
            exe = os.path.basename(os.readlink("/proc/%d/exe" % pid))
            with open("/proc/%d/cmdline" % pid, "rb") as f:
                argv = [a.decode(errors="replace") for a in f.read().split(b"\0") if a]
            if not argv or not (exe in ("claude", "claude.exe") or os.path.basename(argv[0]) == "claude"):
                continue
            if any(a in ("-p", "--print", "--version", "-v") for a in argv[1:]) or \
                    (len(argv) > 1 and argv[1] in ("plugin", "mcp", "auth", "config", "update", "doctor")):
                continue
            cwd = os.readlink("/proc/%d/cwd" % pid)
            _, start = proc_info(pid)
        except (OSError, ValueError, IndexError):
            continue
        reg = registry.get(pid, {})
        sid = reg.get("sessionId")
        started = btime + int(start) // tick
        proj = os.path.join(CLAUDE_DIR, "projects", re.sub(r"[^a-zA-Z0-9]", "-", cwd))
        path = os.path.join(proj, sid + ".jsonl") if sid else None
        if not path or not os.path.exists(path):
            cands = [p for p in glob.glob(os.path.join(proj, "*.jsonl"))
                     if UUID.match(os.path.basename(p)[:-6]) and os.path.getmtime(p) >= started - 2]
            path = max(cands, key=os.path.getmtime) if cands else None
            sid = os.path.basename(path)[:-6] if path else ""
        scan = scan_transcript(path) if path else None
        mtime = os.path.getmtime(path) if path else started
        pane, window = "", ""
        p = pid
        for _ in range(32):
            if p in panes:
                pane, window = panes[p]
                break
            try:
                p, _ = proc_info(p)
            except (OSError, ValueError, IndexError):
                break
            if p <= 1:
                break
        status = reg.get("status") or ""
        if status not in ("busy", "idle"):
            recent = time.time() - mtime < 120
            status = "busy" if scan and recent and scan["last"] in ("user", "tool_result", "assistant_tool") else "idle"
        sessions.append({
            "sessionId": sid, "pid": pid, "pane": pane, "window": window, "cwd": cwd,
            "title": (scan or {}).get("title") or "", "prompt": (scan or {}).get("prompt") or "",
            "status": status, "since": int(mtime), "started": started,
            "tool": (scan or {}).get("tool"), "text": (scan or {}).get("text") or "",
            "model": (scan or {}).get("model") or "", "context": (scan or {}).get("context") or 0,
            "new": not path, "shells": shells.get(pid, 0), "proc": "%d:%s" % (pid, start),
            "interrupted": (scan or {}).get("stopped") or [] if status != "busy" else [],
        })
    # features: deliveries beyond replies that this relay understands (an older
    # relay would take an unknown kind for a reply).
    return {"agent": AGENT, "identity": identity(), "sessions": sessions, "features": ["interrupt"]}


def report_activity():
    while True:
        try:
            call("POST", "/relay/activity", collect_activity(), timeout=10)
        except (urllib.error.URLError, OSError, ValueError):
            pass
        except Exception as e:  # noqa: BLE001 - keep reporting whatever one pass hit
            print("activity: %s" % e, file=sys.stderr, flush=True)
        time.sleep(4)


# ---- conversation: a session's transcript as chat entries, for the web UI ------------------
# Read on request (delivery kind "transcript") from a byte position on, so a live
# chat only fetches what was appended. Steps are named in words (dateo Trace); tool
# names and arguments travel as details.

def transcript_path(sid):
    hits = glob.glob(os.path.join(CLAUDE_DIR, "projects", "*", sid + ".jsonl"))
    return max(hits, key=os.path.getmtime) if hits else None


def transcript_cwd(path):
    try:
        with open(path, errors="replace") as f:
            for line in f:
                if '"cwd"' in line:
                    cwd = json.loads(line).get("cwd")
                    if cwd:
                        return cwd
    except (OSError, ValueError):
        pass
    return ""


def _base(p):
    return os.path.basename(str(p).rstrip("/")) or str(p)


def step_title(name, inp):
    """What a tool call did, in words."""
    inp = inp if isinstance(inp, dict) else {}
    pick = lambda *ks: next((str(inp[k]) for k in ks if inp.get(k)), "")
    if name == "Bash":
        return inp.get("description") or "Ran a command"
    if name in ("Read", "NotebookRead"):
        return "Read " + _base(pick("file_path", "notebook_path", "path"))
    if name in ("Edit", "MultiEdit", "NotebookEdit"):
        return "Edited " + _base(pick("file_path", "notebook_path"))
    if name == "Write":
        return "Wrote " + _base(pick("file_path"))
    if name == "Grep":
        return "Searched the code for " + pick("pattern")[:80]
    if name == "Glob":
        return "Listed files " + pick("pattern")[:80]
    if name == "WebFetch":
        return "Read " + pick("url")[:100]
    if name == "WebSearch":
        return "Searched the web for " + pick("query")[:80]
    if name in ("Task", "Agent"):
        return "Ran an agent: " + (pick("description") or pick("prompt")[:60])
    if name == "TodoWrite":
        return "Updated the to-do list"
    if name == "AskUserQuestion":
        return "Asked you a question"
    if name.startswith("mcp__"):
        parts = name.split("__")
        return "Used %s (%s)" % (parts[-1].replace("_", " "), parts[1] if len(parts) > 2 else "MCP")
    return "Used " + name


def _text_of(c):
    if isinstance(c, str):
        return c
    if isinstance(c, list):
        return "\n".join(x.get("text", "") for x in c if isinstance(x, dict) and x.get("type") == "text")
    return ""


COMMAND = re.compile(r"<command-name>([^<]*)</command-name>")


def conversation(sid, cursor=0, limit=400):
    """Entries of a session from byte position cursor on (0: the last `limit`)."""
    if not UUID.match(sid or ""):
        return None, "invalid session id"
    path = transcript_path(sid)
    if not path:  # a session that has just started has no transcript yet
        return {"session": sid, "cursor": 0, "size": 0, "entries": [], "reset": False, "more": False}, None
    size = os.path.getsize(path)
    reset = cursor > size
    if reset:
        cursor = 0
    with open(path, "rb") as f:
        f.seek(cursor)
        data = f.read(size - cursor)
    end = data.rfind(b"\n") + 1
    entries, usage_seen = [], set()
    for raw in data[:end].splitlines():
        try:
            d = json.loads(raw)
        except ValueError:
            continue
        if not isinstance(d, dict) or d.get("isSidechain"):
            continue
        t, ts, uid = d.get("type"), d.get("timestamp"), d.get("uuid") or ""
        msg = d.get("message") if isinstance(d.get("message"), dict) else {}
        if t == "system" and d.get("subtype") == "compact_boundary":
            entries.append({"id": uid, "kind": "marker", "ts": ts, "text": "Earlier messages were summarized for the model"})
        elif t == "user" and not d.get("isMeta"):
            content = msg.get("content")
            if d.get("isCompactSummary"):
                continue
            for i, block in enumerate(content if isinstance(content, list) else []):
                if isinstance(block, dict) and block.get("type") == "tool_result":
                    out = _text_of(block.get("content")).strip()
                    entries.append({"id": "%s/%d" % (uid, i), "kind": "result", "ts": ts, "tool": block.get("tool_use_id", ""),
                                    "error": bool(block.get("is_error")), "text": out[:600], "lines": out.count("\n") + 1 if out else 0})
            text = _text_of(content).strip()
            if not text:
                continue
            m = COMMAND.search(text)
            if m:
                entries.append({"id": uid, "kind": "marker", "ts": ts, "text": "Command " + m.group(1).strip()})
            elif not text.startswith("<"):
                entries.append({"id": uid, "kind": "user", "ts": ts, "text": text[:20000]})
        elif t == "assistant":
            mid = msg.get("id") or uid
            u = msg.get("usage") if isinstance(msg.get("usage"), dict) else None
            for i, block in enumerate(msg.get("content") or []):
                if not isinstance(block, dict):
                    continue
                e = None
                if block.get("type") == "text" and block.get("text", "").strip():
                    e = {"id": "%s/%d" % (uid, i), "kind": "text", "ts": ts, "text": block["text"][:40000]}
                elif block.get("type") == "tool_use":
                    inp = block.get("input")
                    e = {"id": block.get("id") or "%s/%d" % (uid, i), "kind": "tool", "ts": ts, "name": block.get("name", ""),
                         "title": step_title(block.get("name", ""), inp), "detail": json.dumps(inp, ensure_ascii=False)[:4000]}
                if e is None:
                    continue
                if u and mid not in usage_seen:  # one API response, counted once
                    usage_seen.add(mid)
                    e["model"] = msg.get("model") or ""
                    e["usage"] = {"in": (u.get("input_tokens") or 0) + (u.get("cache_read_input_tokens") or 0) + (u.get("cache_creation_input_tokens") or 0),
                                  "out": u.get("output_tokens") or 0}
                entries.append(e)
    more = False
    if cursor == 0 and len(entries) > limit:
        entries, more = entries[-limit:], True
    return {"session": sid, "cursor": cursor + end, "size": size, "entries": entries, "reset": reset, "more": more}, None


# ---- usage: tokens per hour, model and session, plus the plan limits -------------------------
# For the web inbox's usage page. Transcripts are read incrementally like above; the
# broker prices the tokens. One API response is written as several transcript lines
# with the same message id, so each message counts once (its last line wins).

USAGE_DAYS = 35
LIMITS_EVERY = 300
_usage = {}      # transcript path -> {"off", "msgs": {key: row}}
_titles = {}     # session id -> title
_cwds = {}       # session id -> working folder
_custom = set()  # sessions the user named (/rename): their title wins
_limits = {"at": 0, "data": {}}


def _ts(value):
    try:
        return datetime.datetime.fromisoformat(str(value).replace("Z", "+00:00")).timestamp()
    except ValueError:
        return None


def scan_usage(path, cutoff):
    try:
        size = os.path.getsize(path)
    except OSError:
        return
    s = _usage.get(path)
    if s is None or size < s["off"]:
        s = {"off": 0, "msgs": {}}
        _usage[path] = s
    if size == s["off"]:
        return
    with open(path, "rb") as f:
        f.seek(s["off"])
        data = f.read(size - s["off"])
    end = data.rfind(b"\n") + 1
    base = s["off"]
    s["off"] += end
    pos = base
    for raw in data[:end].splitlines(keepends=True):
        here, pos = pos, pos + len(raw)
        line = raw.decode("utf-8", "replace")
        if '"custom-title"' in line or '"ai-title"' in line:
            try:
                d = json.loads(line)
            except ValueError:
                continue
            sid = d.get("sessionId")
            if sid and d.get("type") == "custom-title" and d.get("customTitle"):
                _titles[sid] = d["customTitle"]
                _custom.add(sid)
            elif sid and d.get("aiTitle") and sid not in _custom:
                _titles[sid] = d["aiTitle"]
            continue
        if '"usage"' not in line:
            continue
        try:
            d = json.loads(line)
        except ValueError:
            continue
        msg = d.get("message") if isinstance(d, dict) else None
        u = msg.get("usage") if isinstance(msg, dict) else None
        model = (msg or {}).get("model") or ""
        if not isinstance(u, dict) or not model or model.startswith("<"):
            continue
        t = _ts(d.get("timestamp"))
        if t is None or t < cutoff:
            continue
        cc = u.get("cache_creation") if isinstance(u.get("cache_creation"), dict) else None
        inp = int(u.get("input_tokens") or 0)
        out = int(u.get("output_tokens") or 0)
        cr = int(u.get("cache_read_input_tokens") or 0)
        if cc is not None:
            cw5, cw1 = int(cc.get("ephemeral_5m_input_tokens") or 0), int(cc.get("ephemeral_1h_input_tokens") or 0)
        else:
            cw5, cw1 = int(u.get("cache_creation_input_tokens") or 0), 0
        if not (inp or out or cr or cw5 or cw1):
            continue
        if u.get("speed") == "fast":
            model += ":fast"
        elif model.startswith("claude-haiku-5-5") and inp + cw5 + cw1 + cr > 100000:
            model += ":long"  # Haiku 5.5 bills prompts over 100K tokens at its higher rates
        sid = d.get("sessionId") or os.path.basename(path)[:-6]
        if d.get("cwd") and not d.get("isSidechain"):
            _cwds[sid] = d["cwd"]
        key = (msg.get("id"), d.get("requestId")) if msg.get("id") else (path, here)
        s["msgs"][key] = (int(t) // 3600 * 3600, model, sid, inp, out, cw5, cw1, cr)


def plan_limits():
    """Plan type and limit use of the logged-in account; the token never leaves this process."""
    if time.time() - _limits["at"] < LIMITS_EVERY:
        return _limits["data"]
    _limits["at"] = time.time()
    out = {"plan": {}, "limits": {}, "limitsError": "", "limitsAt": int(time.time())}
    try:
        with open(os.path.join(CLAUDE_DIR, ".credentials.json")) as f:
            oauth = (json.load(f) or {}).get("claudeAiOauth") or {}
    except (OSError, ValueError, AttributeError):
        oauth = {}
    out["plan"] = {"subscriptionType": oauth.get("subscriptionType") or "", "rateLimitTier": oauth.get("rateLimitTier") or ""}
    token, expires = oauth.get("accessToken"), (oauth.get("expiresAt") or 0) / 1000
    if not token:
        out["limitsError"] = "not logged in"
    elif expires and expires < time.time():
        out["limitsError"] = "login expired"
    else:
        req = urllib.request.Request("https://api.anthropic.com/api/oauth/usage", headers={
            "Authorization": "Bearer " + token, "anthropic-beta": "oauth-2025-04-20",
            "Content-Type": "application/json", "User-Agent": "claude-stack-relay"})
        try:
            with urllib.request.urlopen(req, timeout=15) as resp:
                data = json.load(resp)
            out["limits"] = {k: {"utilization": v.get("utilization"), "resets_at": v.get("resets_at")}
                             for k, v in data.items() if isinstance(v, dict) and v.get("utilization") is not None}
        except urllib.error.HTTPError as e:
            out["limitsError"] = "HTTP %d" % e.code
        except (urllib.error.URLError, OSError, ValueError) as e:
            out["limitsError"] = str(e)[:120]
    token = None
    _limits["data"] = out
    return out


def collect_usage():
    now = time.time()
    cutoff = now - USAGE_DAYS * 86400
    paths = set()
    for path in glob.iglob(os.path.join(CLAUDE_DIR, "projects", "**", "*.jsonl"), recursive=True):
        try:
            if os.path.getmtime(path) < cutoff:
                continue
        except OSError:
            continue
        paths.add(path)
        scan_usage(path, cutoff)
    for gone in set(_usage) - paths:
        del _usage[gone]
    # A resumed or forked session copies earlier messages into its new file: count each once.
    msgs = {}
    for s in _usage.values():
        msgs.update(s["msgs"])
    rows = {}
    for hour, model, sid, *n in msgs.values():
        if hour < cutoff:
            continue
        r = rows.get((hour, model, sid))
        if r is None:
            rows[(hour, model, sid)] = n + [1]
        else:
            for i, v in enumerate(n):
                r[i] += v
            r[5] += 1
    sids = {k[2] for k in rows}
    report = {"agent": AGENT, "identity": identity(), "generated": int(now),
              "rows": [[h, m, sid, *n] for (h, m, sid), n in sorted(rows.items())],
              "sessions": {sid: {"title": _titles.get(sid, ""), "cwd": _cwds.get(sid, "")} for sid in sids}}
    report.update(plan_limits())
    return report


def report_usage():
    while True:
        try:
            call("POST", "/relay/usage", collect_usage(), timeout=20)
        except (urllib.error.URLError, OSError, ValueError):
            pass
        except Exception as e:  # noqa: BLE001 - keep reporting whatever one pass hit
            print("usage: %s" % e, file=sys.stderr, flush=True)
        time.sleep(60)


def main():
    threading.Thread(target=report_activity, daemon=True).start()
    threading.Thread(target=report_usage, daemon=True).start()
    print("stack-inbox-relay: agent %s, broker %s" % (AGENT, BASE), flush=True)
    while True:
        try:
            alive = ",".join(alive_claudes())
            status, d = call("GET", "/relay/next?agent=%s&alive=%s" % (AGENT, alive))
            if status != 200 or not d:
                continue
            pane, data = d.get("pane", ""), None
            if d.get("kind") == "start":
                pane, err = start_session(d.get("cwd", ""), d.get("text", ""), d.get("session", ""))
            elif d.get("kind") == "interrupt":
                err = interrupt(pane, d.get("proc", ""))
            elif d.get("kind") == "transcript":
                try:
                    data, err = conversation(d.get("session", ""), int(d.get("cursor") or 0))
                except (OSError, ValueError) as e:
                    err = "could not read the transcript: %s" % e
            else:
                err = inject(pane, d.get("text", ""), d.get("proc", ""))
            call("POST", "/relay/done", {"id": d.get("id"), "ok": err is None, "error": err or "", "pane": pane or "", "data": data}, timeout=20)
            print("%s %s: %s" % (d.get("kind") or "reply", pane or "-", err or "ok"), flush=True)
        except (urllib.error.URLError, OSError, ValueError) as e:
            print("broker unavailable: %s" % e, file=sys.stderr, flush=True)
            time.sleep(5)


if __name__ == "__main__":
    main()
