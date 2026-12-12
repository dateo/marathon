# Runs INSIDE an agent container: `python3 -c <this> list` or `... delete <id> [--end]`.
# Reads Claude Code's own session files under ~/.claude; prints JSON.
import datetime
import glob
import hashlib
import json
import os
import re
import shutil
import signal
import subprocess
import sys
import time

BASE = os.path.join(os.path.expanduser("~"), ".claude")
UUID = re.compile(r"^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")


def proc_start(pid):
    try:
        with open("/proc/%d/stat" % pid) as f:
            stat = f.read()
        return stat[stat.rindex(")") + 2:].split()[19]  # field 22: starttime
    except (OSError, ValueError, IndexError):
        return None


def live_sessions():
    """Running Claude processes register in ~/.claude/sessions/<pid>.json."""
    live = {}
    for path in glob.glob(os.path.join(BASE, "sessions", "*.json")):
        try:
            with open(path) as f:
                d = json.load(f)
        except (OSError, ValueError):
            continue
        pid, sid = d.get("pid"), d.get("sessionId")
        if not isinstance(pid, int) or not sid:
            continue
        started = proc_start(pid)
        if started is None or (d.get("procStart") and str(d["procStart"]) != started):
            continue  # stale entry or recycled pid
        live[sid] = {"pid": pid, "status": d.get("status") or "", "name": d.get("name") or ""}
    return live


# ---- running claude processes ------------------------------------------------
# The registry above is only written once a session is fully started (not during
# first-run onboarding, for example), so running processes are also found
# directly in /proc and mapped to their tmux pane.

NON_INTERACTIVE = {"plugin", "plugins", "mcp", "auth", "config", "update", "doctor", "install",
                   "setup-token", "migrate-installer", "agents"}


def proc_stat(pid):
    with open("/proc/%d/stat" % pid) as f:
        stat = f.read()
    return stat[stat.rindex(")") + 2:].split()  # [0]=state [1]=ppid [19]=starttime


def boot_time():
    with open("/proc/stat") as f:
        for line in f:
            if line.startswith("btime"):
                return int(line.split()[1])
    return 0


def tmux_panes():
    try:
        out = subprocess.run(["tmux", "list-panes", "-a", "-F",
                              "#{pane_pid} #{session_name}:#{window_index}.#{pane_index} #{window_name}"],
                             capture_output=True, text=True, timeout=5).stdout
    except (OSError, subprocess.SubprocessError):
        return {}
    panes = {}
    for line in out.splitlines():
        parts = line.split(" ", 2)
        if len(parts) >= 2 and parts[0].isdigit():
            panes[int(parts[0])] = {"target": parts[1], "window": parts[2] if len(parts) > 2 else ""}
    return panes


def pane_of(pid, panes):
    for _ in range(64):
        if pid in panes:
            return panes[pid]
        try:
            pid = int(proc_stat(pid)[1])
        except (OSError, ValueError, IndexError):
            return None
        if pid <= 1:
            return None
    return None


def claude_processes():
    procs, panes = [], tmux_panes()
    btime, tick = boot_time(), os.sysconf("SC_CLK_TCK")
    for d in os.listdir("/proc"):
        if not d.isdigit():
            continue
        pid = int(d)
        try:
            with open("/proc/%d/cmdline" % pid, "rb") as f:
                args = [a.decode(errors="replace") for a in f.read().split(b"\0") if a]
            exe = os.path.basename(os.readlink("/proc/%d/exe" % pid))
            cwd = os.readlink("/proc/%d/cwd" % pid)
            stat = proc_stat(pid)
        except (OSError, ValueError):
            continue
        if not args:
            continue
        if os.path.basename(args[0]) == "claude" or exe in ("claude", "claude.exe"):
            rest = args[1:]
        elif os.path.basename(args[0]) in ("node", "bun") and len(args) > 1 and "claude-code" in args[1]:
            rest = args[2:]
        else:
            continue
        if stat[0] in ("Z", "T", "t"):
            continue
        words = [a for a in rest if not a.startswith("-")]
        if (words and words[0] in NON_INTERACTIVE) or \
                any(a in ("-p", "--print", "-v", "--version", "-h", "--help") for a in rest):
            continue
        sid = None
        for flag in ("--resume", "-r", "--session-id"):
            if flag in rest:
                i = rest.index(flag)
                if i + 1 < len(rest) and UUID.match(rest[i + 1]):
                    sid = rest[i + 1]
        procs.append({"pid": pid, "cwd": cwd, "sid": sid, "pane": pane_of(pid, panes),
                      "started": btime + int(stat[19]) // tick, "continue": "-c" in rest or "--continue" in rest})
    return procs


def project_dir(cwd):
    return re.sub(r"[^a-zA-Z0-9]", "-", cwd)


def text_of(content):
    if isinstance(content, str):
        return content
    if isinstance(content, list):
        for c in content:
            if isinstance(c, dict) and c.get("type") == "text":
                return c.get("text") or ""
    return ""


def ts(value):
    try:
        return int(datetime.datetime.fromisoformat(str(value).replace("Z", "+00:00")).timestamp())
    except ValueError:
        return None


# Parsed transcripts are cached by (size, mtime) in the container's /tmp, so a
# refresh only re-reads sessions that changed. Nothing is written under ~/.claude.
CACHE = os.path.join("/tmp", "stackctl-sessions-%d.json" % os.getuid())
CACHE_VERSION = 4  # 4: compactions


def load_cache():
    try:
        with open(CACHE) as f:
            data = json.load(f)
        return data.get("entries", {}) if data.get("version") == CACHE_VERSION else {}
    except (OSError, ValueError):
        return {}


def save_cache(entries):
    try:
        tmp = CACHE + ".tmp"
        with open(tmp, "w") as f:
            json.dump({"version": CACHE_VERSION, "entries": entries}, f)
        os.chmod(tmp, 0o600)
        os.replace(tmp, CACHE)
    except OSError:
        pass


COMMAND = re.compile(r"<command-name>([^<]*)</command-name>")
SKILL_LOADED = "Base directory for this skill:"


def scan(path):
    st = os.stat(path)
    info = {"id": os.path.basename(path)[:-6], "project": os.path.basename(os.path.dirname(path)),
            "size": st.st_size, "lastActivity": int(st.st_mtime), "cwd": "", "gitBranch": "",
            "title": "", "firstPrompt": "", "started": None, "prompts": 0, "model": "",
            "usage": {"input": 0, "output": 0, "cacheWrite": 0, "cacheRead": 0, "messages": 0},
            "context": 0, "models": {}, "skills": {}, "compactions": 0}
    custom = ai = summary = None
    command = ""  # the last /command typed: a skill when Claude Code loads one right after it
    seen = set()
    with open(path, errors="replace") as f:
        for line in f:
            need = not info["cwd"] or info["started"] is None or not info["firstPrompt"]
            marker = '"custom-title"' in line or '"ai-title"' in line or '"type":"summary"' in line
            # Tool results are also "user" records but never prompts, and huge.
            is_user = '"type":"user"' in line and '"tool_use_id"' not in line
            has_usage = '"usage"' in line and '"type":"assistant"' in line
            # A skill the agent loaded with its Skill tool, or one loaded after a /command.
            skill = '"Skill"' in line or SKILL_LOADED in line
            compact = '"compact_boundary"' in line
            if not (need or marker or is_user or has_usage or skill or compact):
                continue
            try:
                d = json.loads(line)
            except ValueError:
                continue
            if not isinstance(d, dict):
                continue
            t = d.get("type")
            if t == "custom-title":
                custom = d.get("customTitle") or custom
            elif t == "ai-title":
                ai = d.get("aiTitle") or ai
            elif t == "summary":
                summary = d.get("summary") or summary
            if not info["cwd"] and d.get("cwd"):
                info["cwd"] = d["cwd"]
            if not info["gitBranch"] and d.get("gitBranch"):
                info["gitBranch"] = d["gitBranch"]
            if info["started"] is None and d.get("timestamp"):
                info["started"] = ts(d["timestamp"])
            # Claude Code compacted the main thread's context (auto or /compact).
            if t == "system" and d.get("subtype") == "compact_boundary" and not d.get("isSidechain"):
                info["compactions"] += 1
            msg = d.get("message")
            if t == "assistant" and isinstance(msg, dict) and isinstance(msg.get("usage"), dict):
                key = (msg.get("id"), d.get("requestId"))
                # One API response is split over several records with the same usage.
                if not key[0] or key not in seen:
                    seen.add(key)
                    u, agg = msg["usage"], info["usage"]
                    fresh = u.get("input_tokens") or 0
                    cw = u.get("cache_creation_input_tokens") or 0
                    cr = u.get("cache_read_input_tokens") or 0
                    out = u.get("output_tokens") or 0
                    agg["input"] += fresh
                    agg["cacheWrite"] += cw
                    agg["cacheRead"] += cr
                    agg["output"] += out
                    agg["messages"] += 1
                    model = msg.get("model") or ""
                    if model and not model.startswith("<"):
                        info["model"] = model
                        info["models"][model] = info["models"].get(model, 0) + out
                    if not d.get("isSidechain"):
                        info["context"] = fresh + cw + cr  # size of the last main-thread request
            if t == "assistant" and isinstance(msg, dict) and isinstance(msg.get("content"), list):
                for block in msg["content"]:
                    if isinstance(block, dict) and block.get("type") == "tool_use" and block.get("name") == "Skill":
                        name = (block.get("input") or {}).get("skill") or (block.get("input") or {}).get("command") or ""
                        if isinstance(name, str) and name.strip():
                            name = name.strip().lstrip("/")
                            info["skills"][name] = info["skills"].get(name, 0) + 1
            if t == "user" and d.get("isMeta") and not d.get("sourceToolUseID") and command:
                if text_of((msg or {}).get("content")).lstrip().startswith(SKILL_LOADED):
                    info["skills"][command] = info["skills"].get(command, 0) + 1
                command = ""
            if t == "user" and not d.get("isMeta") and not d.get("isSidechain"):
                text = text_of((d.get("message") or {}).get("content")).strip()
                m = COMMAND.search(text)
                command = m.group(1).strip().lstrip("/") if m else ""
                if text and not text.startswith("<"):
                    info["prompts"] += 1
                    if not info["firstPrompt"]:
                        info["firstPrompt"] = " ".join(text.split())[:300]
    info["title"] = custom or ai or summary or ""
    return info


def cmd_list():
    registry = live_sessions()
    by_id = {}
    cache, fresh_cache = load_cache(), {}
    for path in glob.glob(os.path.join(BASE, "projects", "*", "*.jsonl")):
        if not UUID.match(os.path.basename(path)[:-6]):
            continue
        try:
            st = os.stat(path)
            stamp = [st.st_size, st.st_mtime]
            hit = cache.get(path)
            s = hit["info"] if hit and hit.get("stamp") == stamp else scan(path)
        except OSError:
            continue
        fresh_cache[path] = {"stamp": stamp, "info": dict(s)}
        s["live"] = registry.get(s["id"])
        by_id[s["id"]] = s
    save_cache(fresh_cache)
    pending = []
    sid_of_pid = {v["pid"]: k for k, v in registry.items()}
    for p in claude_processes():
        sid = sid_of_pid.get(p["pid"]) or p["sid"]
        if not sid:
            # No registry entry yet: the newest transcript in its project that
            # was written after the process started is the one it works on.
            best = None
            for path in glob.glob(os.path.join(BASE, "projects", project_dir(p["cwd"]), "*.jsonl")):
                cand = os.path.basename(path)[:-6]
                s = by_id.get(cand)
                if s and s["lastActivity"] >= p["started"] - 2 and not (s["live"] or {}).get("pid") \
                        and (best is None or s["lastActivity"] > best["lastActivity"]):
                    best = s
            sid = best["id"] if best else None
        live = dict(registry.get(sid) or {"pid": p["pid"], "status": "", "name": ""})
        live["pid"] = p["pid"]
        if p["pane"]:
            live["tmux"], live["window"] = p["pane"]["target"], p["pane"]["window"]
        if sid and sid in by_id:
            by_id[sid]["live"] = live
        else:
            pending.append({"id": sid or "", "pending": True, "project": project_dir(p["cwd"]),
                            "cwd": p["cwd"], "gitBranch": "", "title": "", "firstPrompt": "",
                            "prompts": 0, "size": 0, "started": p["started"], "model": "", "context": 0,
                            "usage": {"input": 0, "output": 0, "cacheWrite": 0, "cacheRead": 0, "messages": 0},
                            "models": {}, "skills": {},
                            "lastActivity": p["started"], "live": live})
    sessions = pending + sorted(by_id.values(), key=lambda s: s["lastActivity"], reverse=True)
    print(json.dumps(sessions))


def wait_gone(pid, started, seconds):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        if proc_start(pid) != started:
            return True
        time.sleep(0.1)
    return proc_start(pid) != started


def end_session(sid):
    """Ends the Claude process of a live session that is not working on a turn,
    and closes the tmux pane it ran in. Returns an error text or None."""
    live = live_sessions().get(sid)
    pid = live["pid"] if live else None
    if pid is None:
        pid = next((p["pid"] for p in claude_processes() if p["sid"] == sid), None)
    if pid is None:
        return None  # not running (any more)
    if live and live["status"] == "busy":
        return "the session is working on a turn; interrupt it or wait until the turn has finished"
    started = proc_start(pid)
    if started is None:
        return None
    pane = pane_of(pid, tmux_panes())
    try:
        os.kill(pid, signal.SIGTERM)
        if not wait_gone(pid, started, 5):
            os.kill(pid, signal.SIGKILL)
            if not wait_gone(pid, started, 2):
                return "the session's Claude process (pid %d) did not exit" % pid
    except ProcessLookupError:
        pass
    except PermissionError:
        return "not allowed to end the session's Claude process (pid %d)" % pid
    if pane:
        # The pane now holds only the shell Claude fell back to (claude; exec bash -l).
        try:
            subprocess.run(["tmux", "kill-pane", "-t", pane["target"]], capture_output=True, timeout=5)
        except (OSError, subprocess.SubprocessError):
            pass
    return None


# A session's temporary folders in <tmp>/claude-<uid>: the scratchpad s/<n>/
# (n: the first 8 bytes of sha256(session id), big-endian, mod 10^12; Claude
# Code's own scheme) and <project>/<session id>/ with background task output.
# agents/inbox-relay.py removes the same folders when a session ends.
def temp_dirs(sid):
    root = os.path.join(os.environ.get("CLAUDE_CODE_TMPDIR") or "/tmp", "claude-%d" % os.getuid())
    pad = str(int.from_bytes(hashlib.sha256(sid.encode()).digest()[:8], "big") % 10**12)
    dirs = [os.path.join(root, "s", pad)] + glob.glob(os.path.join(root, "-*", sid))
    return [d for d in dirs if os.path.isdir(d) and not os.path.islink(d)]


def unsaved_work(path, depth=4):
    """A git checkout below path with uncommitted changes or commits on no
    remote branch, or "": deleting a session never deletes work."""
    git = ["git", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false"]
    base = path.rstrip("/").count("/")
    for top, dirs, files in os.walk(path):
        if ".git" in dirs or ".git" in files:
            try:
                st = subprocess.run(git + ["-C", top, "status", "--porcelain"], capture_output=True, text=True, timeout=20)
                ahead = subprocess.run(git + ["-C", top, "log", "--branches", "--not", "--remotes", "-1", "--format=%h"],
                                       capture_output=True, text=True, timeout=20)
            except (OSError, subprocess.SubprocessError):
                return top
            if st.returncode != 0 or st.stdout.strip() or ahead.stdout.strip():
                return top
        if top.count("/") - base >= depth:
            dirs[:] = []
        else:
            dirs[:] = [d for d in dirs if d not in (".git", "node_modules")]
    return ""


def rmtree(path):
    """shutil.rmtree that also removes read-only trees (Go's module cache makes
    its folders 0555, so plain rmtree fails on a scratchpad with GOMODCACHE)."""
    def writable(func, p, _exc):
        try:
            os.chmod(os.path.dirname(p), 0o755)
            if os.path.isdir(p) and not os.path.islink(p):
                os.chmod(p, 0o755)
            func(p)
        except OSError:
            pass
    shutil.rmtree(path, onerror=writable)


def cmd_delete(sid, end=False):
    if not UUID.match(sid):
        return {"ok": False, "error": "invalid session id"}
    if end:
        err = end_session(sid)
        if err:
            return {"ok": False, "error": err}
    if sid in live_sessions():
        return {"ok": False, "error": "session is running; exit it first"}
    targets = glob.glob(os.path.join(BASE, "projects", "*", sid + ".jsonl"))
    if not targets:
        return {"ok": False, "error": "session not found"}
    targets += glob.glob(os.path.join(BASE, "projects", "*", sid))  # subagent transcripts
    targets += [os.path.join(BASE, "file-history", sid), os.path.join(BASE, "session-env", sid),
                os.path.join(BASE, "tasks", sid)]
    targets += glob.glob(os.path.join(BASE, "todos", sid + "*"))
    removed, kept = [], []
    for p in temp_dirs(sid):
        work = unsaved_work(p)
        if work:
            kept.append("%s: unsaved git work in %s" % (p, work))
        else:
            targets.append(p)
    for p in targets:
        if os.path.isdir(p) and not os.path.islink(p):
            rmtree(p)
        elif os.path.lexists(p):
            os.remove(p)
        else:
            continue
        removed.append(p)
    return {"ok": True, "removed": removed, "kept": kept}


if __name__ == "__main__":
    if len(sys.argv) >= 2 and sys.argv[1] == "list":
        cmd_list()
    elif len(sys.argv) >= 3 and sys.argv[1] == "delete":
        print(json.dumps(cmd_delete(sys.argv[2], "--end" in sys.argv[3:])))
    else:
        print(json.dumps({"ok": False, "error": "usage: list | delete <id> [--end]"}))
        sys.exit(2)
