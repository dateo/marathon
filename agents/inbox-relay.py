#!/usr/bin/env python3
"""Carries out what the inbox (stackctl or the web) asks of this agent: pastes
replies into the tmux pane of the Claude session they belong to, and starts new
Claude sessions in new windows of the agent's "code" tmux session. Runs in the
background in every agent (started by agent-entrypoint) and long-polls the
session broker. Installed as /usr/local/bin/stack-inbox-relay.
"""
import base64
import datetime
import json
import os
import re
import shlex
import signal
import socket
import glob
import hashlib
import shutil
import subprocess
import tempfile
import sys
import threading
import time
import urllib.error
import urllib.request

BASE = os.environ.get("STACK_INBOX_URL", "http://session-broker:8790").rstrip("/")
AGENT = os.environ.get("STACK_AGENT_NAME") or socket.gethostname()
# This agent's own token for the broker's hook listener (scripts/agents-config.py).
TOKEN = os.environ.get("BROKER_HOOK_TOKEN", "")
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


def interactive_claude(argv):
    """True for an interactive Claude Code session's command line: not -p
    runs, subcommands (mcp, auth, ...) or Claude Code's background processes
    (bg-pty-host, bg-spare: pre-started helpers that register like sessions)."""
    if not argv or os.path.basename(argv[0]) not in ("claude", "claude.exe"):
        return False
    rest = argv[1:]
    if any(a in ("-p", "--print", "--version", "-v") or a.startswith("--bg-") for a in rest):
        return False
    return not (rest and (rest[0].startswith("bg-") or rest[0] in ("plugin", "mcp", "auth", "config", "update", "doctor", "daemon")))


def under_claude_helper(pid, info):
    """True if pid runs below a Claude Code helper (its daemon, a bg-* process):
    a background session in the daemon's own terminal, not one in tmux, even
    though its ancestry reaches a tmux pane. info(pid) -> (ppid, argv)."""
    seen = set()
    ppid, _ = info(pid)
    while ppid > 1 and ppid not in seen:
        seen.add(ppid)
        nxt, argv = info(ppid)
        if argv and os.path.basename(argv[0]) in ("claude", "claude.exe") and not interactive_claude(argv):
            return True
        ppid = nxt
    return False


def proc_argv(pid):
    """(ppid, argv) of a process, (0, []) when it is gone."""
    try:
        with open("/proc/%d/cmdline" % pid, "rb") as f:
            argv = [a.decode(errors="replace") for a in f.read().split(b"\0") if a]
        return proc_info(pid)[0], argv
    except (OSError, ValueError, IndexError):
        return 0, []


def parse_panes(out):
    """tmux list-panes -a output (pane_pid pane_id session:window) as pid ->
    (pane, window). A pane shows once per session of its group; the web
    terminal's view-* sessions are views of code, so code's name wins."""
    panes = {}
    for line in out.splitlines():
        parts = line.split()
        if len(parts) != 3 or not parts[0].isdigit() or parts[2].startswith("view-"):
            continue
        pid = int(parts[0])
        if pid not in panes or parts[2].startswith("code:"):
            panes[pid] = (parts[1], parts[2])
    return panes


def alive_claudes():
    """'pid:starttime' of every running interactive Claude process."""
    out = []
    for d in os.listdir("/proc"):
        if not d.isdigit():
            continue
        try:
            with open("/proc/%s/cmdline" % d, "rb") as f:
                argv = [a.decode(errors="replace") for a in f.read().split(b"\0") if a]
            if interactive_claude(argv):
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
            return "that session is no longer running in pane %s" % pane
    elif not any(owns_pane(p, pane) for p in alive_claudes()):
        return "pane %s no longer runs the agent (now: %s)" % (pane, r.stdout.strip() or "?")
    return None


# Claude Code asks some questions on its own screen before a session starts (trust
# this folder, approve a project's .mcp.json servers). No hook fires for them, so the
# relay reads the screen of sessions that have no transcript yet and reports a
# selection list it finds there; the inbox answers by moving to the option.

SEPARATOR = re.compile(r"^\s*[─━═-]{10,}\s*$")


def parse_dialog(screen):
    """A selection list on screen: {text, options, selected, kind} or None."""
    lines = screen.rstrip("\n").split("\n")
    sel = next((i for i in range(len(lines) - 1, -1, -1) if lines[i].lstrip().startswith("❯ ")), None)
    if sel is None:
        return None
    col = len(lines[sel]) - len(lines[sel].lstrip())

    def option(line):
        if len(line) <= col + 2 or line[:col].strip():
            return None
        head, body = line[col:col + 2], line[col + 2:]
        if head not in ("❯ ", "  ") or not body.strip() or body[0] == " ":
            return None
        return re.sub(r"^\d+\.\s+", "", body.strip())

    first = sel
    while first > 0 and option(lines[first - 1]) is not None:
        first -= 1
    last = sel
    while last + 1 < len(lines) and option(lines[last + 1]) is not None:
        last += 1
    options = [option(lines[i]) for i in range(first, last + 1)]
    if len(options) < 2:
        return None
    top = first - 1
    while top >= 0 and not SEPARATOR.match(lines[top]):
        top -= 1
    text = "\n".join(l.rstrip() for l in lines[top + 1:first]).strip()
    text = re.sub(r"\n{3,}", "\n\n", text)[:3000]
    kind = "trust" if re.search(r"trust this folder|Quick safety check", text + " ".join(options), re.I) else "other"
    return {"text": text, "options": options, "selected": sel - first, "kind": kind}


def pane_dialog(pane):
    r = tmux("capture-pane", "-p", "-J", "-t", pane)
    return parse_dialog(r.stdout) if r.returncode == 0 else None


ANSI = re.compile(r"\x1b\[[0-9;?]*[A-Za-z]")


def input_suggestion(screen):
    """Claude Code's suggested next prompt: the dimmed text (ESC[2m) in the input
    box between two rules after a turn; "" for typed text, an empty box or any
    other screen. Claude Code shows it only, so the screen is the one source."""
    raw = screen.rstrip("\n").split("\n")
    plain = [ANSI.sub("", l) for l in raw]
    at = next((i for i in range(len(plain) - 1, 0, -1) if plain[i].startswith("❯")), None)
    if at is None or not SEPARATOR.match(plain[at - 1]):
        return ""
    rest = raw[at].split("❯", 1)[1].lstrip("  ")
    if not rest.startswith("\x1b[2m"):
        return ""
    parts = [plain[at][1:]]
    for line in plain[at + 1:]:
        if SEPARATOR.match(line):
            return " ".join(" ".join(p.split()) for p in parts if p.strip())[:500]
        parts.append(line)
    return ""  # no rule below: not the input box


def pane_suggestion(pane):
    r = tmux("capture-pane", "-p", "-e", "-t", pane)
    return input_suggestion(r.stdout) if r.returncode == 0 else ""


def select_option(pane, proc, label):
    """Move the selection to the option labelled label and confirm it."""
    err = check_pane(pane, proc)
    if err:
        return err
    for _ in range(16):
        d = pane_dialog(pane)
        if not d:
            return "the question is no longer on screen"
        if label not in d["options"]:
            return "the question on screen changed"
        target = d["options"].index(label)
        if target == d["selected"]:
            r = tmux("send-keys", "-t", pane, "Enter")
            return None if r.returncode == 0 else (r.stderr.strip() or "tmux send-keys failed")
        tmux("send-keys", "-t", pane, "Down" if target > d["selected"] else "Up")
        time.sleep(0.15)
    return "could not reach the option"


def interrupt(pane, proc):
    """Esc, as in the terminal: Claude stops the current turn and waits."""
    err = check_pane(pane, proc)
    if err:
        return err
    r = tmux("send-keys", "-t", pane, "Escape")
    return None if r.returncode == 0 else (r.stderr.strip() or "tmux send-keys failed")


def process_gone(pid, start):
    try:
        return stat(pid)[1] != start
    except (OSError, ValueError, IndexError):
        return True


def end_session(pane, proc):
    """Ends an idle Claude session (the broker asks once its team task is
    finished): its process exits and its tmux pane closes. The transcript stays,
    so the session can be resumed."""
    err = check_pane(pane, proc)
    if err:
        return err
    pid, start = proc.split(":")
    pid = int(pid)
    for f in glob.glob(os.path.join(CLAUDE_DIR, "sessions", "*.json")):
        try:
            with open(f) as fh:
                d = json.load(fh)
        except (OSError, ValueError):
            continue
        if d.get("pid") == pid and d.get("status") == "busy":
            return "the session is working on a turn"
    try:
        os.kill(pid, signal.SIGTERM)
        for sig, seconds in ((None, 5), (signal.SIGKILL, 2)):
            if sig:
                os.kill(pid, sig)
            deadline = time.monotonic() + seconds
            while time.monotonic() < deadline and not process_gone(pid, start):
                time.sleep(0.1)
            if process_gone(pid, start):
                break
        else:
            return "the session's agent process (pid %d) did not exit" % pid
    except ProcessLookupError:
        pass
    except PermissionError:
        return "not allowed to end the session's agent process (pid %d)" % pid
    tmux("kill-pane", "-t", pane)  # it holds only the shell Claude fell back to
    return None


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


TEAM_ID = re.compile(r"^t_[0-9a-f]{16}$")
TASK_ID = re.compile(r"^k_[0-9a-f]{16}$")
SPAWN_BRANCH = re.compile(r"^spawn/[A-Za-z0-9._-]{1,64}/k_[0-9a-f]{16}$")


# Spawned sessions work only in the shared repositories (the same path in every
# agent), and a folder name tmux won't read as a format (#(...) runs commands).
REPO_ROOTS = [p for p in os.environ.get("STACK_REPO_ROOTS", "").split(":") if p] or [
    os.path.join(os.path.expanduser("~"), "src", "repos"),
    os.path.join(os.path.expanduser("~"), "src", "github.com")]
SAFE_PATH = re.compile(r"^/[A-Za-z0-9._@+/-]+$")
GIT_SAFE = ["-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false"]  # no repository code runs


# New session's folder suggestions: the git repositories below ~/src and the
# shared roots, at most three folders deep, read again every 5 minutes.
_repos = {"at": 0.0, "list": []}


def repo_folders(limit=300):
    if time.time() - _repos["at"] < 300:
        return _repos["list"]
    found = []

    def walk(path, depth):
        if len(found) >= limit:
            return
        if os.path.exists(os.path.join(path, ".git")):
            found.append(path)  # a repository: its own folders are not offered
            return
        if depth >= 3:
            return
        try:
            names = sorted(os.listdir(path))
        except OSError:
            return
        for n in names:
            sub = os.path.join(path, n)
            if not n.startswith(".") and n != "node_modules" and not n.endswith(".worktrees") \
                    and os.path.isdir(sub) and not os.path.islink(sub):
                walk(sub, depth + 1)

    for root in dict.fromkeys([os.path.join(os.path.expanduser("~"), "src"), *REPO_ROOTS]):
        walk(root, 0)
    _repos.update(at=time.time(), list=list(dict.fromkeys(found)))
    return _repos["list"]


# Claude Code options New session may set (claude --help); bypassPermissions and
# dontAsk are left out on purpose.
MODEL_NAME = re.compile(r"^[a-z][a-z0-9.-]{0,63}(\[1m\])?$")
PERMISSION_MODES = ("manual", "acceptEdits", "auto", "plan")
EFFORTS = ("low", "medium", "high", "xhigh", "max")


def start_flags(options):
    """The claude command line flags for New session's options, or an error."""
    o = options if isinstance(options, dict) else {}
    model, mode, effort = o.get("model") or "", o.get("permissionMode") or "", o.get("effort") or ""
    if model and not MODEL_NAME.match(model):
        return None, "invalid model %r" % model
    if mode and mode not in PERMISSION_MODES:
        return None, "invalid permission mode %r" % mode
    if effort and effort not in EFFORTS:
        return None, "invalid effort %r" % effort
    flags = ""
    for name, v in (("--model", model), ("--permission-mode", mode), ("--effort", effort)):
        if v:
            flags += " %s %s" % (name, shlex.quote(v))
    # More folders the session may work in, each its own --add-dir (the option
    # takes several; the prompt comes after "--").
    dirs = o.get("addDirs") or []
    if not isinstance(dirs, list) or len(dirs) > 20:
        return None, "invalid list of folders"
    for d in dirs:
        if not isinstance(d, str) or not d.startswith("/") or ".." in d.split("/") or re.search(r"[\x00-\x1f\x7f]", d):
            return None, "invalid folder %r" % d
        if not os.path.isdir(d):
            return None, "the folder %s does not exist in this agent" % d
        flags += " --add-dir " + shlex.quote(d)
    return flags, None


def make_worktree(root, task, branch):
    """A new git worktree of root for a spawned task, beside it on its own branch:
    <root>.worktrees/<task> on spawn/<team>/<task>. Returns (path, error)."""
    if not TASK_ID.match(task or "") or not SPAWN_BRANCH.match(branch or ""):
        return None, "invalid task or branch"
    if not SAFE_PATH.match(root or "") or ".." in root.split("/"):
        return None, "invalid repository folder %s" % root
    root = os.path.normpath(root)
    if not any(root.startswith(os.path.normpath(r) + "/") for r in REPO_ROOTS):
        return None, "%s is not in the shared repositories (%s)" % (root, ", ".join(REPO_ROOTS))
    if not os.path.isdir(root):
        return None, "the repository %s does not exist in this agent" % root
    git = lambda *a, **k: subprocess.run(["git", *GIT_SAFE, "-C", root, *a], capture_output=True, text=True, **k)
    top = git("rev-parse", "--show-toplevel")
    if top.returncode != 0 or os.path.normpath(top.stdout.strip()) != root:
        return None, "%s is not the top folder of a git repository" % root
    path = root + ".worktrees/" + task
    try:
        # Below the broker's 30 s for a delivery: a late success would start an orphan.
        r = git("worktree", "add", path, "-b", branch, timeout=20)
    except subprocess.TimeoutExpired:
        drop_worktree(root, path, branch)
        return None, "git worktree add took too long"
    if r.returncode != 0:
        return None, "git worktree add failed: " + (r.stderr.strip() or r.stdout.strip())
    return path, None


# CLAUDE_JSON is Claude Code's user config, which holds the folders it trusts.
CLAUDE_JSON = os.path.join(os.path.expanduser("~"), ".claude.json")


def trust_repository(root, path=None):
    """Marks root as trusted in Claude Code's config, as answering its trust
    question does: a session in a worktree asks for the repository itself, a
    trusted parent folder does not count. Only for a spawn the human allowed
    (phei's spawn rule). Writes just this key, and only when it is missing; a
    running Claude may rewrite the file at the same moment, so it is read back,
    and a lost write only brings the question back. Returns whether it is trusted."""
    path = path or CLAUDE_JSON
    def trusted():
        try:
            with open(path) as f:
                return bool(((json.load(f).get("projects") or {}).get(root) or {}).get("hasTrustDialogAccepted"))
        except (OSError, ValueError, AttributeError):
            return False
    if trusted():
        return True
    try:
        with open(path) as f:
            data = json.load(f)
        data.setdefault("projects", {}).setdefault(root, {})["hasTrustDialogAccepted"] = True
        fd, tmp = tempfile.mkstemp(prefix=".claude.json.", dir=os.path.dirname(path))
        with os.fdopen(fd, "w") as f:
            json.dump(data, f, indent=2)
        os.chmod(tmp, 0o600)
        os.replace(tmp, path)
    except (OSError, ValueError, AttributeError) as e:
        print("trust %s: %s" % (root, e), file=sys.stderr, flush=True)
        return False
    return trusted()


def drop_worktree(root, path, branch):
    """Removes a worktree whose session could not start, and its branch."""
    subprocess.run(["git", *GIT_SAFE, "-C", root, "worktree", "remove", "--force", path], capture_output=True)
    subprocess.run(["git", *GIT_SAFE, "-C", root, "branch", "-D", branch], capture_output=True)


def path_in_use(path, proc="/proc"):
    """Whether a process works inside path (its current folder is path or below it)."""
    for pid in os.listdir(proc) if os.path.isdir(proc) else []:
        if not pid.isdigit():
            continue
        try:
            cwd = os.readlink(os.path.join(proc, pid, "cwd"))
        except OSError:
            continue
        if cwd == path or cwd.startswith(path + "/"):
            return True
    return False


def spawn_cleanup(entry, proc="/proc"):
    """After a spawned session ended: removes its worktree <root>.worktrees/<task>
    and its spawn/<team>/<task> branch, but never work. git itself refuses a
    worktree with changes or untracked files (no --force) and a branch that is not
    merged (-d, not -D); both then stay for you. Nothing is removed while a process
    still works inside the worktree. Returns what happened, for the log."""
    task, cwd = entry.get("task") or "", entry.get("cwd") or ""
    if not TASK_ID.match(task) or not cwd or not SAFE_PATH.match(cwd) or ".." in cwd.split("/"):
        return "no spawned worktree"
    path, suffix = os.path.normpath(cwd), ".worktrees/" + task
    root = path[:-len(suffix)] if path.endswith(suffix) else ""
    if not root or not any(root.startswith(os.path.normpath(r) + "/") for r in REPO_ROOTS):
        return "no spawned worktree"
    if not os.path.isdir(path):
        return "worktree %s is gone already" % path
    if path_in_use(path, proc):
        return "kept %s: a process still works in it" % path
    run = lambda where, *a: subprocess.run(["git", *GIT_SAFE, "-C", where, *a], capture_output=True, text=True, timeout=20)
    try:
        branch = run(path, "rev-parse", "--abbrev-ref", "HEAD").stdout.strip()
        r = run(root, "worktree", "remove", path)
        if r.returncode != 0:
            return "kept %s: %s" % (path, (r.stderr or r.stdout).strip()[:200])
        if not SPAWN_BRANCH.match(branch) or not branch.endswith("/" + task):
            return "removed %s" % path
        b = run(root, "branch", "-d", branch)
        if b.returncode != 0:
            return "removed %s, kept branch %s: not merged" % (path, branch)
        return "removed %s and branch %s" % (path, branch)
    except (subprocess.TimeoutExpired, OSError) as e:
        return "kept %s: %s" % (path, e)


def spawn_cleanup_later(entries):
    """Cleans up after ended spawned sessions off the reporting thread."""
    def run():
        for e in entries:
            print("spawn cleanup: %s" % spawn_cleanup(e), flush=True)
    if entries:
        threading.Thread(target=run, daemon=True).start()


# ---- a session's temporary folders --------------------------------------------------
# Claude Code keeps per-session files in <tmp>/claude-<uid>: the scratchpad
# s/<n>/ (n: the first 8 bytes of sha256(session id), big-endian, mod 10^12;
# Claude Code's own scheme, not documented) and <project>/<session id>/ with the
# output of background tasks. Neither goes when the session ends, so builds and
# clones in a scratchpad filled the agents' disks. tui/sessions.py removes the
# same folders when a session is deleted.

UUID = re.compile(r"^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
TEMP_IDLE = 3600  # a leftover is swept once nothing changed in it for this long
TEMP_SWEEP_EVERY = 3600


def claude_temp_root():
    return os.path.join(os.environ.get("CLAUDE_CODE_TMPDIR") or "/tmp", "claude-%d" % os.getuid())


def scratchpad_id(sid):
    return str(int.from_bytes(hashlib.sha256(sid.encode()).digest()[:8], "big") % 10**12)


def session_temp_dirs(sid, root=None):
    """The temporary folders of session sid that exist."""
    root = root or claude_temp_root()
    dirs = [os.path.join(root, "s", scratchpad_id(sid))]
    dirs += glob.glob(os.path.join(root, "-*", sid))
    return [d for d in dirs if os.path.isdir(d) and not os.path.islink(d)]


def unsaved_work(path, depth=4):
    """A git checkout below path with uncommitted changes or commits that are on
    no remote branch, or "". A scratchpad often holds a clone someone works in."""
    base = path.rstrip("/").count("/")
    for top, dirs, files in os.walk(path):
        if ".git" in dirs or ".git" in files:
            run = lambda *a: subprocess.run(["git", *GIT_SAFE, "-C", top, *a], capture_output=True, text=True, timeout=20)
            try:
                status, ahead = run("status", "--porcelain"), run("log", "--branches", "--not", "--remotes", "-1", "--format=%h")
            except (subprocess.TimeoutExpired, OSError):
                return top
            if status.returncode != 0 or status.stdout.strip() or ahead.stdout.strip():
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


def remove_temp_dir(path, proc="/proc"):
    """Removes one temporary folder unless a process works in it or it holds
    unsaved git work. Returns what happened, for the log."""
    if path_in_use(path, proc):
        return "kept %s: a process still works in it" % path
    work = unsaved_work(path)
    if work:
        return "kept %s: unsaved git work in %s" % (path, work)
    rmtree(path)
    if os.path.lexists(path):
        return "could not remove all of %s" % path
    return "removed %s" % path


def last_change(path, depth=2):
    """The newest modification time in the first levels of path."""
    newest, base = 0, path.rstrip("/").count("/")
    for top, dirs, files in os.walk(path):
        for n in [top] + [os.path.join(top, f) for f in files]:
            try:
                newest = max(newest, os.lstat(n).st_mtime)
            except OSError:
                pass
        if top.count("/") - base >= depth:
            dirs[:] = []
    return newest


def sessions_in_use(proc="/proc"):
    """Session ids a process runs or works for: Claude's session registry and
    $CLAUDE_CODE_SESSION_ID of every process (the shells and tools of a session)."""
    used = set()
    for f in glob.glob(os.path.join(CLAUDE_DIR, "sessions", "*.json")):
        try:
            with open(f) as fh:
                d = json.load(fh)
            os.kill(int(d["pid"]), 0)
            used.add(d["sessionId"])
        except (OSError, ValueError, KeyError, TypeError):
            continue
    for pid in os.listdir(proc) if os.path.isdir(proc) else []:
        try:
            with open(os.path.join(proc, pid, "environ"), "rb") as f:
                env = f.read().split(b"\0")
        except OSError:
            continue
        for kv in env:
            if kv.startswith(b"CLAUDE_CODE_SESSION_ID="):
                v = kv.split(b"=", 1)[1].decode(errors="replace")
                if UUID.match(v):
                    used.add(v)
    return used


def temp_sweep(keep, root=None, proc="/proc", now=None):
    """Removes the temporary folders of sessions that ended or were deleted
    before the relay saw it: every one not of a session in keep and unchanged
    for TEMP_IDLE. A scratchpad is only swept while Claude Code's naming is the
    one known here: some session in keep has its scratchpad where we expect it,
    or no session runs at all. Returns what happened, for the log."""
    root, now = root or claude_temp_root(), now or time.time()
    if not os.path.isdir(root):
        return []
    known = {scratchpad_id(s) for s in keep}
    pads = [os.path.join(root, "s", n) for n in os.listdir(os.path.join(root, "s"))] if os.path.isdir(os.path.join(root, "s")) else []
    candidates = []
    if not keep or any(os.path.basename(p) in known for p in pads):
        candidates += [p for p in pads if os.path.basename(p) not in known]
    for project in os.listdir(root):
        pdir = os.path.join(root, project)
        if not project.startswith("-") or not os.path.isdir(pdir) or os.path.islink(pdir):
            continue
        candidates += [os.path.join(pdir, n) for n in os.listdir(pdir) if UUID.match(n) and n not in keep]
    out = []
    for p in candidates:
        if os.path.isdir(p) and not os.path.islink(p) and now - last_change(p) >= TEMP_IDLE:
            out.append(remove_temp_dir(p, proc))
    return out


def temp_cleanup_later(sids):
    """After sessions ended: removes their temporary folders off the reporting thread."""
    def run():
        for sid in sids:
            if sid in sessions_in_use():
                continue  # resumed already
            for d in session_temp_dirs(sid):
                print("temp cleanup: %s" % remove_temp_dir(d), flush=True)
    if sids:
        threading.Thread(target=run, daemon=True).start()


def temp_sweeper():
    """Sweeps leftover temporary folders at start and then every TEMP_SWEEP_EVERY."""
    while True:
        try:
            with _restart["lock"]:
                stopped = set((_restart["state"].get("stopped") or {}).keys())
            for line in temp_sweep(sessions_in_use() | stopped):
                print("temp sweep: %s" % line, flush=True)
        except Exception as e:  # noqa: BLE001 - try again next time
            print("temp sweep: %s" % e, file=sys.stderr, flush=True)
        time.sleep(TEMP_SWEEP_EVERY)


# Where a first prompt waits for its window to read (and remove) it.
PROMPT_DIR = "/tmp"


def running_pane(sid, proc="/proc"):
    """The tmux pane of a Claude process that runs session sid already, or ""."""
    registry = {}
    for f in glob.glob(os.path.join(CLAUDE_DIR, "sessions", "*.json")):
        try:
            with open(f) as fh:
                d = json.load(fh)
            registry[int(d["pid"])] = d.get("sessionId")
        except (OSError, ValueError, KeyError, TypeError):
            continue
    r = tmux("list-panes", "-a", "-F", "#{pane_pid} #{pane_id} #{session_name}:#{window_index}")
    panes = parse_panes(r.stdout) if r.returncode == 0 else {}
    for d in os.listdir(proc) if os.path.isdir(proc) else []:
        if not d.isdigit():
            continue
        pid = int(d)
        try:
            with open(os.path.join(proc, d, "cmdline"), "rb") as f:
                argv = [a.decode(errors="replace") for a in f.read().split(b"\0") if a]
        except OSError:
            continue
        if not interactive_claude(argv) or (registry.get(pid) != sid and sid not in argv):
            continue
        p = pid
        for _ in range(32):
            if p in panes:
                return panes[p][0]
            try:
                p, _ = proc_info(p)
            except (OSError, ValueError, IndexError):
                break
            if p <= 1:
                break
    return ""


def start_session(cwd, prompt, resume="", team="", task="", worktree=None, options=None, title=""):
    """New Claude session in a new window of the "code" tmux session; returns (pane, error).
    With resume (a session ID) it continues that conversation, in its own folder. A
    spawned session (task, for team) works in a new worktree ({root, branch}).
    options: {model, permissionMode, effort, addDirs} for claude's command line.
    title names the new session (name_started) once Claude has written its transcript."""
    flags, err = start_flags(options)
    if err:
        return None, err
    if resume:
        if not UUID.match(resume):
            return None, "invalid session id"
        path = transcript_path(resume)
        if not path:
            return None, "this agent has no session %s" % resume
        # Already running (a resume after a restart that has not reported yet, or a
        # second click): a second process would write the same transcript. The
        # text goes to the running one instead.
        pane = running_pane(resume)
        if pane:
            return pane, inject(pane, prompt) if prompt else None
        cwd = cwd or transcript_cwd(path)
    if team and not TEAM_ID.match(team):
        return None, "invalid team id"
    if task and (not TASK_ID.match(task) or not team):
        return None, "invalid task id, or a task without a team"
    made = None
    if worktree and not resume:
        cwd, err = make_worktree(worktree.get("root", ""), task, worktree.get("branch", ""))
        if err:
            return None, err
        made = (os.path.normpath(worktree["root"]), cwd, worktree["branch"])
        if not trust_repository(made[0]):
            print("spawn: %s is not trusted; the session asks first" % made[0], file=sys.stderr, flush=True)
    cwd = cwd or os.getcwd()
    if not os.path.isdir(cwd):
        return None, "the folder %s does not exist in this agent" % cwd
    args = (" --resume " + resume if resume else "") + flags
    cmd = "claude" + args + "; exec bash -l"
    pfile = None
    if prompt:
        # The prompt goes through a file: a tmux command has a size limit, and
        # "--" keeps a prompt that starts with "-" from being read as an option.
        fd, pfile = tempfile.mkstemp(prefix="stack-prompt-", dir=PROMPT_DIR)
        with os.fdopen(fd, "w") as f:
            f.write(prompt)
        q = shlex.quote(pfile)
        cmd = "p=$(cat %s); rm -f %s; claude%s -- \"$p\"; exec bash -l" % (q, q, args)
    fmt = "#{pane_id}"
    # A team session: phei's hooks join PHEI_TEAM from Claude's environment,
    # and a spawned one takes PHEI_TASK.
    env = ["-e", "PHEI_TEAM=" + team] if team else []
    if task:
        env += ["-e", "PHEI_TASK=" + task]
    if tmux("has-session", "-t", "code").returncode == 0:
        r = tmux("new-window", "-d", "-P", "-F", fmt, "-t", "code:", "-c", cwd, "-n", "claude", *env, cmd)
    else:
        r = tmux("new-session", "-d", "-P", "-F", fmt, "-s", "code", "-c", cwd, "-n", "claude", *env, cmd)
    if r.returncode != 0:
        if made:
            drop_worktree(*made)
        if pfile:
            # No window started, so nothing will read and remove the prompt.
            try:
                os.remove(pfile)
            except OSError:
                pass
        return None, r.stderr.strip() or "tmux could not start the window"
    pane = r.stdout.strip()
    if title.strip() and not resume:
        PENDING_TITLES[pane] = title
    return pane, None


# A spawned session's name, the leader's title for its task, by pane until
# the session there has a transcript to hold it.
PENDING_TITLES = {}


def name_started(sessions):
    """Names the reported sessions whose pane waits for a name (once)."""
    for s in sessions:
        title = PENDING_TITLES.get(s.get("pane"))
        if title and s.get("sessionId") and rename_session(s["sessionId"], title) is None:
            s["title"] = " ".join(title.split())[:200]
            del PENDING_TITLES[s["pane"]]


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


# A first prompt that only sets the session up in a team ("become team leader",
# "join team QA") makes a useless title ("Becoming team leader"), and Claude
# Code never renames a session: the next prompt names it instead.
TEAM_SETUP_RE = re.compile(
    r"^(please\s+)?(become|be|stay|remain|act as)\s+(the\s+)?(team\s+)?lead(er)?\b"
    r"|^(please\s+)?(lead|take the lead of|take the lead in)\s+(the\s+)?team\b"
    r"|^(please\s+)?(join|leave)\s+(the\s+)?team\b", re.I)


def team_setup_prompt(text):
    return len(text) <= 80 and bool(TEAM_SETUP_RE.match(text.strip()))


def session_title(t):
    """t: {custom, ai, setup, next}. A title set by hand wins; after a team-setup
    first prompt, the next prompt; else Claude Code's own title."""
    if t.get("custom"):
        return t["custom"]
    if t.get("setup") and t.get("next"):
        return t["next"]
    return t.get("ai", "")


def note_prompt(t, text):
    """Records a person's prompt for session_title."""
    text = " ".join(text.split())
    if "first" not in t:
        t["first"], t["setup"] = text, team_setup_prompt(text)
    elif t.get("setup") and not t.get("next"):
        t["next"] = text[:160]


SENTENCE_END = re.compile(r"(?<=[.!?])\s")
TASK_CREATED = re.compile(r"Task #(\S+) created successfully")


def step_of_tool(s, name, inp, tid=""):
    """The session's current step from its to-do list (TodoWrite, or TaskCreate
    and TaskUpdate) or its latest progress report, until notify_end. Claude Code
    numbers tasks itself (the list may be shared): a TaskCreate waits for the id
    its result names (task_created)."""
    if name == "TodoWrite":
        now = next((t for t in inp.get("todos") or [] if isinstance(t, dict) and t.get("status") == "in_progress"), None)
        s["step"] = (now.get("activeForm") or now.get("content") or "") if now else ""
    elif name == "TaskCreate":
        if len(s["created"]) > 50:
            s["created"].pop(next(iter(s["created"])))
        s["created"][tid] = inp.get("activeForm") or inp.get("subject") or ""
    elif name == "TaskUpdate":
        tid = str(inp.get("taskId", ""))
        if inp.get("activeForm") or inp.get("subject"):
            s["tasks"][tid] = inp.get("activeForm") or inp["subject"]
        if inp.get("status") == "in_progress":
            s["step"], s["task"] = s["tasks"].get(tid, ""), tid
        elif inp.get("status") in ("completed", "deleted") and s.get("task") == tid:
            s["step"], s["task"] = "", ""
    elif name.endswith("__notify_progress"):
        msg = " ".join(str(inp.get("message") or "").split())
        s["step"] = SENTENCE_END.split(msg, 1)[0][:100]
    elif name.endswith("__notify_end"):
        s["step"] = ""


def task_created(s, line):
    """Names the tasks whose TaskCreate results arrived in this transcript line."""
    try:
        blocks = (json.loads(line).get("message") or {}).get("content") or []
    except (ValueError, AttributeError):
        return
    for b in blocks:
        if isinstance(b, dict) and b.get("tool_use_id") in s["created"]:
            label = s["created"].pop(b["tool_use_id"])
            m = TASK_CREATED.search(_text_of(b.get("content")))
            if m and not b.get("is_error"):
                if len(s["tasks"]) > 200:
                    s["tasks"].pop(next(iter(s["tasks"])))
                s["tasks"][m.group(1)] = label


def scan_transcript(path):
    try:
        size = os.path.getsize(path)
    except OSError:
        return None
    s = _scan.get(path)
    if s is None or size < s["off"]:
        s = {"off": 0, "title": "", "prompt": "", "tool": None, "text": "", "last": "", "model": "", "context": 0,
             "bg": {}, "stopped": [], "titles": {}, "step": "", "tasks": {}, "created": {}}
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
                t = s["titles"]
                if d.get("type") == "custom-title":
                    t["custom"] = d.get("customTitle") or ""  # empty: back to Claude Code's own
                elif d.get("aiTitle"):
                    t["ai"] = d["aiTitle"]
                s["title"] = session_title(t)
            except ValueError:
                pass
            continue
        if '"type":"user"' in line:
            if '"tool_use_id"' in line:
                s["last"] = "tool_result"
                if s["created"]:
                    task_created(s, line)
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
                s["step"] = ""
                s["last"] = "user"
                s["prompt"] = s["prompt"] or " ".join(text.split())[:160]
                note_prompt(s["titles"], text)
                s["title"] = session_title(s["titles"])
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
                    step_of_tool(s, block.get("name", ""), inp, block.get("id", ""))
                    s["tool"] = {"name": block.get("name", ""), "detail": tool_detail(block.get("name", ""), block.get("input")),
                                 "title": step_title(block.get("name", ""), inp), "at": d.get("timestamp") or ""}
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
            _identity["data"] = {k: v for k, v in json.loads(out).items() if k in ("label", "alias", "email", "organization")}
        except (OSError, ValueError, subprocess.SubprocessError):
            pass
        _identity["at"] = time.time()
    return _identity["data"]


def status_of(reg, scan, mtime):
    """(status, waitingFor) of a session: Claude Code's registry says busy, idle,
    shell (the turn ended, background work still runs: counted as idle here, the
    caller marks it as background) or waiting (a question, permission or other
    dialog on screen, waitingFor says which); an older Claude Code without it is
    judged by its transcript."""
    status = reg.get("status") or ""
    if status == "waiting":
        return status, reg.get("waitingFor") or ""
    if status == "shell":
        return "idle", ""
    if status not in ("busy", "idle"):
        recent = time.time() - mtime < 120
        status = "busy" if scan and recent and scan["last"] in ("user", "tool_result", "assistant_tool") else "idle"
    return status, ""


def collect_activity():
    registry = {}
    for f in glob.glob(os.path.join(CLAUDE_DIR, "sessions", "*.json")):
        try:
            with open(f) as fh:
                d = json.load(fh)
            registry[int(d["pid"])] = d
        except (OSError, ValueError, KeyError, TypeError):
            continue
    r = tmux("list-panes", "-a", "-F", "#{pane_pid} #{pane_id} #{session_name}:#{window_index}")
    panes = parse_panes(r.stdout) if r.returncode == 0 else {}
    # Background Bash commands (run_in_background) are Claude's child shells started
    # from its shell snapshot; an idle session with some left continues on its own.
    # shells_since: when the youngest started (make up waits for young ones only).
    btime = next((int(l.split()[1]) for l in open("/proc/stat") if l.startswith("btime")), 0)
    tick = os.sysconf("SC_CLK_TCK")
    shells, shells_since = {}, {}
    for d in os.listdir("/proc"):
        if not d.isdigit():
            continue
        try:
            with open("/proc/%s/cmdline" % d, "rb") as f:
                if b"/shell-snapshots/" not in f.read():
                    continue
            ppid, start = proc_info(int(d))
            shells[ppid] = shells.get(ppid, 0) + 1
            shells_since[ppid] = max(shells_since.get(ppid, 0), btime + int(start) // tick)
        except (OSError, ValueError, IndexError):
            continue
    sessions = []
    for d in os.listdir("/proc"):
        if not d.isdigit():
            continue
        pid = int(d)
        try:
            with open("/proc/%d/cmdline" % pid, "rb") as f:
                argv = [a.decode(errors="replace") for a in f.read().split(b"\0") if a]
            if not interactive_claude(argv) or under_claude_helper(pid, proc_argv):
                continue
            cwd = os.readlink("/proc/%d/cwd" % pid)
            _, start = proc_info(pid)
        except (OSError, ValueError, IndexError):
            continue
        reg = registry.get(pid, {})
        if reg.get("procStart") and str(reg["procStart"]) != start:
            reg = {}  # left by an earlier process with the same pid (a container restart reuses pids)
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
        status, waiting_for = status_of(reg, scan, mtime)
        sessions.append({
            "sessionId": sid, "pid": pid, "pane": pane, "window": window, "cwd": cwd,
            "task": process_var(pid, "PHEI_TASK", TASK_ID),
            "title": (scan or {}).get("title") or "", "prompt": (scan or {}).get("prompt") or "",
            "status": status, "waitingFor": waiting_for, "step": (scan or {}).get("step") or "",
            "since": int(mtime), "started": started,
            "tool": (scan or {}).get("tool"), "text": (scan or {}).get("text") or "",
            "model": (scan or {}).get("model") or "", "context": (scan or {}).get("context") or 0,
            # Claude Code's "shell": background work it waits on that the
            # /proc scan may not see (a Monitor, a background agent).
            "new": not path, "shells": max(shells.get(pid, 0), 1 if reg.get("status") == "shell" else 0), "proc": "%d:%s" % (pid, start),
            # Claude's "shell" status alone: since it set it.
            "shellsSince": shells_since.get(pid) or (int(reg.get("updatedAt") or 0) // 1000 if reg.get("status") == "shell" else 0),
            "interrupted": (scan or {}).get("stopped") or [] if status != "busy" else [],
            # A session without a transcript may be waiting at a startup question.
            "dialog": pane_dialog(pane) if pane and not path else None,
            # Claude Code's suggested next prompt, once the turn has ended.
            "suggestion": pane_suggestion(pane) if pane and path and status == "idle" else "",
        })
    at = _repos["at"]
    repos = repo_folders()
    if _repos["at"] != at or time.time() - _repos.get("sent", 0) > 60:  # also for a broker that restarted
        _repos["sent"] = time.time()
    else:
        repos = None
    # features: deliveries beyond replies that this relay understands (an older
    # relay would take an unknown kind for a reply).
    name_started(sessions)
    return {"agent": AGENT, "identity": identity(), "sessions": sessions, "restarted": restart_report(sessions),
            # The repositories only after a new scan (5 minutes) or once a minute: the broker keeps the last list.
            **({"repos": repos} if repos is not None else {}),
            "features": ["interrupt", "mcp", "dialog", "team", "restarted", "spawn", "rename", "images", "end", "start-options", "artifacts", "uploads"]}


# ---- sessions stopped by a restart ---------------------------------------------------------
# stack-live.json (on the agent's volume): the sessions running now ("live")
# and those a container restart stopped ("stopped"). The relay only starts
# with its container, so at start "live" becomes "stopped"; the web UI offers
# to resume them. A session that ends while the relay runs leaves "live" (a
# normal end); one running again leaves "stopped".

RESTART_FILE = os.path.join(os.path.expanduser("~"), ".claude", "stack-live.json")
_restart = {"state": {"live": {}, "stopped": {}}, "lock": threading.Lock()}


def restart_load(path):
    try:
        with open(path) as f:
            d = json.load(f)
        return {"live": dict(d.get("live") or {}), "stopped": dict(d.get("stopped") or {})}
    except (OSError, ValueError, AttributeError, TypeError):
        return {"live": {}, "stopped": {}}


def restart_save(path, state):
    tmp = path + ".tmp"
    try:
        with open(tmp, "w") as f:
            json.dump(state, f)
        os.replace(tmp, path)
    except OSError:
        pass


def restart_start(state):
    stopped = dict(state.get("stopped") or {})
    stopped.update(state.get("live") or {})
    return {"live": {}, "stopped": stopped}


def restart_pass(state, live):
    stopped = {sid: e for sid, e in (state.get("stopped") or {}).items() if sid not in live}
    return {"live": dict(live), "stopped": stopped}


def restart_dismiss(state, sid):
    stopped = dict(state.get("stopped") or {})
    stopped.pop(sid, None)
    return {"live": dict(state.get("live") or {}), "stopped": stopped}


def process_var(pid, key, pattern):
    """A variable of a Claude process's environment (PHEI_TEAM of a team session,
    PHEI_TASK of a spawned one) when it matches pattern, or ""."""
    prefix = key.encode() + b"="
    try:
        with open("/proc/%d/environ" % pid, "rb") as f:
            for kv in f.read().split(b"\0"):
                if kv.startswith(prefix):
                    v = kv[len(prefix):].decode(errors="replace")
                    return v if pattern.match(v) else ""
    except OSError:
        pass
    return ""


def restart_report(sessions):
    """Records this pass's live sessions; returns the stopped ones for the broker."""
    var = lambda s, key, pattern: process_var(s["pid"], key, pattern) if s.get("pid") else ""
    live = {s["sessionId"]: {"cwd": s.get("cwd") or "", "window": s.get("window") or "",
                             "team": var(s, "PHEI_TEAM", TEAM_ID), "task": var(s, "PHEI_TASK", TASK_ID),
                             "title": s.get("title") or ""}
            for s in sessions if s.get("sessionId")}
    with _restart["lock"]:
        # Sessions that left "live" while the relay runs ended normally (a restart
        # makes them "stopped" instead): a spawned one's worktree can go.
        gone = [(sid, e) for sid, e in (_restart["state"].get("live") or {}).items() if sid not in live]
        ended = [e for sid, e in gone if e.get("task")]
        state = restart_pass(_restart["state"], live)
        if state != _restart["state"]:
            _restart["state"] = state
            restart_save(RESTART_FILE, state)
        stopped = [dict(e, sessionId=sid) for sid, e in sorted(state["stopped"].items())]
    spawn_cleanup_later(ended)
    temp_cleanup_later([sid for sid, _ in gone])
    note_session_tasks(live)
    return stopped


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


def rename_session(sid, name):
    """Names a session from the web UI: appends the record /rename writes, so
    Claude Code's own lists show the name too. An empty name goes back to
    Claude Code's own title."""
    path = transcript_path(sid) if UUID.match(sid or "") else None
    if not path:
        return "no transcript for this session"
    rec = {"type": "custom-title", "customTitle": " ".join(name.split())[:200], "sessionId": sid}
    try:
        with open(path, "a") as f:
            f.write(json.dumps(rec, ensure_ascii=False, separators=(",", ":")) + "\n")
    except OSError as e:
        return "could not write the transcript: %s" % e
    return None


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
        if len(parts) > 2 and (parts[1] in ("playwright", "qemu") or parts[1].startswith("chrome-devtools")):
            words = browser_step(parts[-1], inp, pick)
            if words:
                return words
        return "Used %s (%s)" % (parts[-1].replace("_", " "), parts[1] if len(parts) > 2 else "MCP")
    return "Used " + name


def browser_step(tool, inp, pick):
    """A browser (Playwright, Chrome DevTools) or VM (qemu) step in words, or ""."""
    tool = tool[len("browser_"):] if tool.startswith("browser_") else tool
    what = (pick("element", "name") or "an element")[:80]
    words = {
        "navigate": "Opened " + pick("url")[:100], "navigate_page": "Opened " + (pick("url")[:100] or "a page"),
        "new_page": "Opened " + (pick("url")[:100] or "a new page"), "navigate_back": "Went back a page",
        "take_screenshot": "Took a screenshot", "snapshot": "Read the page", "take_snapshot": "Read the page",
        "click": "Clicked " + what, "hover": "Pointed at " + what, "type": "Typed into " + what,
        "fill": "Filled in a field", "fill_form": "Filled in a form", "select_option": "Picked an option in " + what,
        "press_key": "Pressed " + (pick("key")[:40] or "a key"), "wait_for": "Waited for " + (pick("text")[:60] or "the page"),
        "evaluate": "Ran a script in the page", "evaluate_script": "Ran a script in the page",
        "close": "Closed the browser", "close_page": "Closed the page", "resize": "Resized the window",
        "console_messages": "Read the console", "list_console_messages": "Read the console",
        "network_requests": "Read the network requests", "list_network_requests": "Read the network requests",
        "vm_start": "Started the VM " + pick("name")[:40], "vm_stop": "Stopped the VM " + pick("name")[:40],
        "vm_screenshot": "Took a screenshot of the VM " + pick("name")[:40],
        "vm_console_read": "Read the console of the VM " + pick("name")[:40],
        "vm_console_send": "Typed on the console of the VM " + pick("name")[:40],
        "vm_send_keys": "Pressed keys in the VM " + pick("name")[:40],
    }.get(tool, "")
    return words.strip()


def _text_of(c):
    if isinstance(c, str):
        return c
    if isinstance(c, list):
        return "\n".join(x.get("text", "") for x in c if isinstance(x, dict) and x.get("type") == "text")
    return ""


COMMAND = re.compile(r"<command-name>([^<]*)</command-name>")
# Claude Code's hidden message with a skill's text, right after the /name that started it.
SKILL_LOADED = ("Base directory for this skill:", 'This skill is served by MCP server "')
# Images in the conversation (a tool's screenshot, a pasted picture) are listed
# by reference: "<line offset>/<block>" or "<line offset>/<block>/<item>"; the
# web UI loads each one on its own (delivery kind "image", chat_image).
IMAGE_TYPES = ("image/png", "image/jpeg", "image/gif", "image/webp")
IMAGE_REF = re.compile(r"^(\d{1,15})/(\d{1,4})(?:/(\d{1,4}))?$")
# Playwright MCP reports the page after each step ("- Page URL: …").
PAGE_URL = re.compile(r"(?m)^\s*-\s*Page URL:\s*(\S+)")
PAGE_TITLE = re.compile(r"(?m)^\s*-\s*Page Title:\s*(.*\S)")


def _image(c):
    """The media type of an image content block with base64 data, else None."""
    src = c.get("source") if isinstance(c, dict) and c.get("type") == "image" else None
    if isinstance(src, dict) and src.get("type") == "base64" and src.get("media_type") in IMAGE_TYPES and src.get("data"):
        return src["media_type"]
    return None


def _images(items, prefix):
    out = []
    for j, c in enumerate(items if isinstance(items, list) else []):
        kind = _image(c)
        if kind:
            out.append({"ref": "%s/%d" % (prefix, j), "type": kind, "bytes": len(c["source"]["data"]) * 3 // 4})
    return out


# Files the user adds to a message in the web UI's chat (delivery kind
# "upload"): saved under ~/chat-uploads/<session>/, which managed-settings.json
# lets Claude read without asking; the message names the path.
UPLOAD_DIR = os.path.join(os.path.expanduser("~"), "chat-uploads")
UPLOAD_MAX = 20 << 20


def upload_name(name):
    """A safe file name from the browser's: no folders, no control or shell characters."""
    base = re.split(r"[\\/]", str(name or ""))[-1].strip()
    base = re.sub(r"[^\w.+-]+", "_", base).strip("._") or "file"
    stem, ext = os.path.splitext(base)
    return stem[:80] + ext[:16]


def save_upload(sid, name, data):
    """Saves one file of a chat message; returns ({path, bytes}, None) or (None, error)."""
    if not UUID.match(sid or ""):
        return None, "invalid session id"
    try:
        raw = base64.b64decode(data or "", validate=True)
    except (ValueError, TypeError):
        return None, "the file is not base64"
    if not raw:
        return None, "the file is empty"
    if len(raw) > UPLOAD_MAX:
        return None, "the file is larger than 20 MB"
    folder = os.path.join(UPLOAD_DIR, sid)
    os.makedirs(folder, mode=0o700, exist_ok=True)
    stem, ext = os.path.splitext(upload_name(name))
    for n in range(1000):
        path = os.path.join(folder, stem + ("-%d" % n if n else "") + ext)
        try:
            fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)  # never over an earlier file
        except FileExistsError:
            continue
        with os.fdopen(fd, "wb") as fh:
            fh.write(raw)
        return {"path": path, "bytes": len(raw)}, None
    return None, "too many files with this name"


def chat_image(sid, ref):
    """One image of a session's transcript, by the reference conversation() gave."""
    if not UUID.match(sid or ""):
        return None, "invalid session id"
    m = IMAGE_REF.match(ref or "")
    if not m:
        return None, "invalid image reference"
    path = transcript_path(sid)
    if not path:
        return None, "no transcript for this session"
    off, i = int(m.group(1)), int(m.group(2))
    with open(path, "rb") as f:
        if off > 0:  # the reference must point at the start of a line
            f.seek(off - 1)
            if f.read(1) != b"\n":
                return None, "no image there"
        f.seek(off)
        line = f.readline()
    try:
        d = json.loads(line)
        block = d["message"]["content"][i]
        if m.group(3) is not None:
            block = block["content"][int(m.group(3))]
    except (ValueError, KeyError, IndexError, TypeError):
        return None, "no image there"
    kind = _image(block)
    if not kind:
        return None, "no image there"
    return {"type": kind, "data": block["source"]["data"]}, None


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
    skills = None  # the skills Claude Code lists to the session, as its listings say
    pos = cursor
    for raw in data[:end].splitlines(keepends=True):
        off, pos = pos, pos + len(raw)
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
                    e = {"id": "%s/%d" % (uid, i), "kind": "result", "ts": ts, "tool": block.get("tool_use_id", ""),
                         "error": bool(block.get("is_error")), "text": out[:600], "lines": out.count("\n") + 1 if out else 0}
                    images = _images(block.get("content"), "%d/%d" % (off, i))
                    if images:
                        e["images"] = images
                    url = PAGE_URL.search(out)
                    if url:
                        title = PAGE_TITLE.search(out)
                        e["page"] = {"url": url.group(1)[:2000], "title": title.group(1)[:300] if title else ""}
                    entries.append(e)
            text = _text_of(content).strip()
            pasted = [{"ref": "%d/%d" % (off, i), "type": _image(b), "bytes": len(b["source"]["data"]) * 3 // 4}
                      for i, b in enumerate(content if isinstance(content, list) else []) if _image(b)]
            if not text and not pasted:
                continue
            m = COMMAND.search(text)
            if m:
                entries.append({"id": uid, "kind": "marker", "ts": ts, "text": "Command " + m.group(1).strip()})
            elif pasted or not text.startswith("<"):
                e = {"id": uid, "kind": "user", "ts": ts, "text": "" if text.startswith("<") else text[:20000]}
                if pasted:
                    e["images"] = pasted
                entries.append(e)
        elif t == "user":  # isMeta: hidden from the conversation
            if entries and entries[-1].get("kind") == "marker" and entries[-1]["text"].startswith("Command ") \
                    and _text_of(msg.get("content")).lstrip().startswith(SKILL_LOADED):
                entries[-1]["skill"] = True  # the command was a skill, not a built-in like /clear
        elif t == "attachment":
            # A message typed while Claude worked and read within the running
            # turn: Claude Code keeps it as an attachment, not a user message.
            a = d.get("attachment") if isinstance(d.get("attachment"), dict) else {}
            prompt = a.get("prompt")
            text = (prompt if isinstance(prompt, str) else _text_of(prompt)).strip()
            if a.get("type") == "queued_command" and a.get("commandMode") == "prompt" and text and not text.startswith("<"):
                entries.append({"id": uid, "kind": "user", "ts": ts, "text": text[:20000], "midTurn": True})
            elif a.get("type") == "skill_listing" and isinstance(a.get("names"), list):
                # The whole list at the start and after a compaction, the skills
                # added since in between. Sent as one entry with the whole list.
                names = [n for n in a["names"] if isinstance(n, str)]
                skills = names if a.get("isInitial") or skills is None else skills + [n for n in names if n not in skills]
                entries.append({"id": uid, "kind": "skills", "ts": ts, "names": skills[:500]})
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
        last_skills = next((e for e in reversed(entries) if e["kind"] == "skills"), None)
        entries, more = entries[-limit:], True
        if last_skills and last_skills not in entries:  # the list the session has now, however long ago it came
            entries.insert(0, last_skills)
    return {"session": sid, "cursor": cursor + end, "size": size, "entries": entries, "reset": reset, "more": more}, None


# ---- usage: tokens per hour, model and session, plus the plan limits -------------------------
# For the web inbox's usage page. Transcripts are read incrementally like above; the
# broker prices the tokens. One API response is written as several transcript lines
# with the same message id, so each message counts once (its last line wins).

USAGE_DAYS = 35
LIMITS_EVERY = 300
_usage = {}      # transcript path -> {"off", "msgs": {key: row}, "compact", "fails", "cmds"}
# Messages of transcripts that are gone (a deleted session, Claude Code's cleanup):
# kept, so their tokens and costs stay in the report for the USAGE_DAYS window.
USAGE_KEPT = os.path.join(os.path.expanduser("~"), ".claude", "stack-usage-kept.json")
_kept = None     # {"msgs": {key: row}, "titles": {sid: title}, "cwds": {sid: cwd}}; loaded on first use
_titles = {}     # session id -> title
_cwds = {}       # session id -> working folder
_title_parts = {}  # session id -> {custom, ai, first, setup, next} for session_title
_limits = {"at": 0, "data": {}}


def _ts(value):
    try:
        return datetime.datetime.fromisoformat(str(value).replace("Z", "+00:00")).timestamp()
    except ValueError:
        return None


def command_key(cmd):
    """A Bash command as the failing-command breaker compares it: spaces collapsed, cut short."""
    return " ".join(str(cmd).split())[:200]


def note_breaker_signs(s, line, path):
    """What phei's circuit breakers count, per session of one transcript: the
    main thread's compactions, and how often each Bash command failed."""
    try:
        d = json.loads(line)
    except ValueError:
        return
    if not isinstance(d, dict):
        return
    sid = d.get("sessionId") or os.path.basename(path)[:-6]
    if d.get("type") == "system" and d.get("subtype") == "compact_boundary":
        if not d.get("isSidechain"):
            comp = s.setdefault("compact", {})
            comp[sid] = comp.get(sid, 0) + 1
        return
    content = (d.get("message") or {}).get("content")
    if not isinstance(content, list):
        return
    cmds = s.setdefault("cmds", {})
    for block in content:
        if not isinstance(block, dict):
            continue
        if block.get("type") == "tool_use" and block.get("name") == "Bash":
            cmd = command_key((block.get("input") or {}).get("command") or "")
            if cmd:
                cmds[block.get("id")] = cmd
        elif block.get("type") == "tool_result" and block.get("is_error") is True:
            cmd = cmds.get(block.get("tool_use_id"))
            if cmd:
                fails = s.setdefault("fails", {}).setdefault(sid, {})
                fails[cmd] = fails.get(cmd, 0) + 1


def breaker_signs(sid):
    """A session's compactions and its most often failed command over all its transcripts."""
    compactions, fails = 0, {}
    for s in _usage.values():
        compactions += s.get("compact", {}).get(sid, 0)
        for cmd, n in s.get("fails", {}).get(sid, {}).items():
            fails[cmd] = fails.get(cmd, 0) + n
    failing = None
    if fails:
        cmd = max(fails, key=lambda c: (fails[c], c))
        failing = {"command": cmd, "count": fails[cmd]}
    return compactions, failing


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
            if sid:
                t = _title_parts.setdefault(sid, {})
                if d.get("type") == "custom-title":
                    t["custom"] = d.get("customTitle") or ""  # empty: back to Claude Code's own
                elif d.get("aiTitle"):
                    t["ai"] = d["aiTitle"]
                _titles[sid] = session_title(t)
            continue
        if '"compact_boundary"' in line or ('"is_error":true' in line and '"tool_use_id"' in line) or \
                ('"tool_use"' in line and '"Bash"' in line):
            note_breaker_signs(s, line, path)
        if '"type":"user"' in line and '"tool_use_id"' not in line:
            try:
                d = json.loads(line)
            except ValueError:
                continue
            c = (d.get("message") or {}).get("content")
            text = c if isinstance(c, str) else next((x.get("text", "") for x in c or [] if isinstance(x, dict) and x.get("type") == "text"), "")
            sid = d.get("sessionId")
            if sid and text and not text.startswith("<") and not d.get("isMeta") and not d.get("isSidechain"):
                t = _title_parts.setdefault(sid, {})
                note_prompt(t, text)
                if session_title(t):
                    _titles[sid] = session_title(t)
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


def _key_str(key):
    return "\x1f".join(str(k) for k in key)


def load_kept():
    try:
        with open(USAGE_KEPT) as fh:
            d = json.load(fh)
        kept = {"msgs": {k: tuple(v) for k, v in d.get("msgs", {}).items()},
                "titles": dict(d.get("titles", {})), "cwds": dict(d.get("cwds", {}))}
    except (OSError, ValueError, TypeError, AttributeError):
        kept = {"msgs": {}, "titles": {}, "cwds": {}}
    return kept


def save_kept(kept):
    try:
        os.makedirs(os.path.dirname(USAGE_KEPT), exist_ok=True)
        tmp = USAGE_KEPT + ".tmp"
        with open(tmp, "w") as fh:
            json.dump(kept, fh, separators=(",", ":"))
        os.replace(tmp, USAGE_KEPT)
    except OSError as e:
        print("usage: cannot keep the usage of deleted sessions: %s" % e, file=sys.stderr, flush=True)


# Which phei team task each session worked on, so the broker can sum the usage
# of a task (the usage page's Team tasks). A session's $PHEI_TASK is only
# readable while it runs, so the relay notes it then and keeps it as long as the
# session has usage in the window.
SESSION_TASKS = os.path.join(os.path.expanduser("~"), ".claude", "stack-session-tasks.json")
SPAWN_WORKTREE = re.compile(r"\.worktrees/(k_[0-9a-f]{16})(?:/|$)")
_session_tasks = {"map": None, "lock": threading.Lock()}


def _session_tasks_map():
    if _session_tasks["map"] is None:
        try:
            with open(SESSION_TASKS) as fh:
                d = json.load(fh)
            _session_tasks["map"] = {k: v for k, v in d.items() if isinstance(v, str) and TASK_ID.match(v)}
        except (OSError, ValueError, AttributeError):
            _session_tasks["map"] = {}
    return _session_tasks["map"]


def _save_session_tasks(m):
    try:
        tmp = SESSION_TASKS + ".tmp"
        with open(tmp, "w") as fh:
            json.dump(m, fh, separators=(",", ":"))
        os.replace(tmp, SESSION_TASKS)
    except OSError as e:
        print("usage: cannot keep the sessions' tasks: %s" % e, file=sys.stderr, flush=True)


def note_session_tasks(live):
    """Notes the task of every live session that has one (live: sid -> {"task": ...})."""
    with _session_tasks["lock"]:
        m, changed = _session_tasks_map(), False
        for sid, e in live.items():
            task = e.get("task") or ""
            if TASK_ID.match(task) and m.get(sid) != task:
                m[sid], changed = task, True
        if changed:
            _save_session_tasks(m)


def session_task(sid, cwd=""):
    """The task session sid worked on: noted while it ran, else the one its
    spawned worktree is named after, or ""."""
    with _session_tasks["lock"]:
        task = _session_tasks_map().get(sid, "")
    if not task and cwd:
        m = SPAWN_WORKTREE.search(cwd)
        task = m.group(1) if m else ""
    return task


def prune_session_tasks(keep):
    """Forgets the tasks of sessions that are neither in keep nor live any more."""
    with _restart["lock"]:
        live = set((_restart["state"].get("live") or {}).keys())
    with _session_tasks["lock"]:
        m = _session_tasks_map()
        gone = [sid for sid in m if sid not in keep and sid not in live]
        for sid in gone:
            del m[sid]
        if gone:
            _save_session_tasks(m)


def keep_gone(gone, cutoff):
    """Moves the messages of transcripts that are gone into the kept usage, with their
    sessions' titles and folders, and drops kept messages older than the window."""
    global _kept
    if _kept is None:
        _kept = load_kept()
    changed = False
    for path in gone:
        for key, row in _usage.pop(path)["msgs"].items():
            if row[0] >= cutoff:
                _kept["msgs"][_key_str(key)] = row
                sid = row[2]
                for src, dst in ((_titles, "titles"), (_cwds, "cwds")):
                    if src.get(sid):
                        _kept[dst][sid] = src[sid]
                changed = True
    old = [k for k, row in _kept["msgs"].items() if row[0] < cutoff]
    for k in old:
        del _kept["msgs"][k]
    if old:
        live = {row[2] for row in _kept["msgs"].values()}
        for dst in ("titles", "cwds"):
            _kept[dst] = {sid: v for sid, v in _kept[dst].items() if sid in live}
        changed = True
    if changed:
        save_kept(_kept)


def collect_usage():
    global _kept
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
    keep_gone(set(_usage) - paths, cutoff)
    # A resumed or forked session copies earlier messages into its new file: count each once.
    msgs = dict(_kept["msgs"])
    for s in _usage.values():
        msgs.update({_key_str(k): v for k, v in s["msgs"].items()})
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
    prune_session_tasks(sids)
    sessions = {}
    for sid in sids:
        cwd = _cwds.get(sid) or _kept["cwds"].get(sid, "")
        sessions[sid] = {"title": _titles.get(sid) or _kept["titles"].get(sid, ""), "cwd": cwd}
        task = session_task(sid, cwd)
        if task:
            sessions[sid]["task"] = task
            compactions, failing = breaker_signs(sid)
            if compactions:
                sessions[sid]["compactions"] = compactions
            if failing:
                sessions[sid]["failing"] = failing
    report = {"agent": AGENT, "identity": identity(), "generated": int(now),
              "rows": [[h, m, sid, *n] for (h, m, sid), n in sorted(rows.items())],
              "sessions": sessions}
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


# ---- MCP servers: apply the stack list, report the status -----------------------------------
# The stack list (config/mcp-servers.json on the host, mounted at /etc/claude-stack) is
# applied to this agent's user scope with Claude Code's own CLI, so its locking keeps
# ~/.claude.json intact. Only servers the list put there are changed or removed; servers
# added in the agent stay. `claude mcp list` health-checks every server for the status.

MCP_FILE = os.environ.get("STACK_MCP_FILE", "/etc/claude-stack/mcp-servers.json")
# Without a list of its own, an install uses the list marathon ships with.
MCP_DEFAULT = os.path.join(os.path.dirname(MCP_FILE), "mcp-servers.default.json")
MCP_APPLIED = os.path.join(CLAUDE_DIR, "stack-mcp-applied.json")
# Built in, whatever the list says: report_turn at the end of a turn (agents/turn-mcp.py,
# read by the broker from the PostToolUse hook). An entry of the same name in the list
# wins, so `"enabled": false` there switches it off.
MCP_BUILTIN = {"marathon": {"type": "stdio", "command": "stack-turn-mcp"}}
MCP_CHECK_EVERY = 600
_mcp = {"mtime": False, "event": threading.Event()}


def _claude(*args, timeout=60):
    return subprocess.run(["claude", *args], capture_output=True, text=True, timeout=timeout,
                          stdin=subprocess.DEVNULL, cwd=os.path.expanduser("~"))


def _user_mcps():
    try:
        with open(os.path.join(os.path.expanduser("~"), ".claude.json")) as f:
            return json.load(f).get("mcpServers") or {}
    except (OSError, ValueError, AttributeError):
        return {}


def _mcp_applied():
    try:
        with open(MCP_APPLIED) as f:
            return json.load(f)
    except (OSError, ValueError):
        return {}


def _subst(v):
    """{{agent}} is this agent's name; ${VAR} stays for Claude Code to expand."""
    if isinstance(v, str):
        return v.replace("{{agent}}", AGENT)
    if isinstance(v, list):
        return [_subst(x) for x in v]
    if isinstance(v, dict):
        return {k: _subst(x) for k, x in v.items()}
    return v


def mcp_sync():
    """Apply the stack list. Returns None if there is none (older setup), else errors ('' = ok)."""
    try:
        with open(MCP_FILE if os.path.exists(MCP_FILE) else MCP_DEFAULT) as f:
            data = json.load(f)
    except FileNotFoundError:
        return None
    except (OSError, ValueError) as e:
        return "cannot read the stack MCP list: %s" % e
    servers = [s for s in data.get("servers") or [] if isinstance(s, dict) and s.get("name")]
    desired = {s["name"]: _subst(s.get("config") or {}) for s in servers if s.get("enabled", True)}
    listed = {s["name"] for s in servers}
    for name, cfg in MCP_BUILTIN.items():
        if name not in listed:
            desired[name] = cfg
    applied, current, errors = _mcp_applied(), _user_mcps(), []
    for name, cfg in desired.items():
        if current.get(name) != cfg:
            if name in current:
                _claude("mcp", "remove", "-s", "user", name)
            r = _claude("mcp", "add-json", "-s", "user", name, json.dumps(cfg))
            if r.returncode != 0:
                errors.append("%s: %s" % (name, (r.stderr or r.stdout).strip()[:200]))
                continue
            print("mcp: applied %s" % name, flush=True)
        applied[name] = cfg
    for name in [n for n in applied if n not in desired]:
        if current.get(name) == applied[name]:  # still as the list left it
            r = _claude("mcp", "remove", "-s", "user", name)
            if r.returncode != 0:
                errors.append("%s: %s" % (name, (r.stderr or r.stdout).strip()[:200]))
                continue
            print("mcp: removed %s" % name, flush=True)
        del applied[name]
    tmp = MCP_APPLIED + ".tmp"
    with open(tmp, "w") as f:
        json.dump(applied, f)
    os.replace(tmp, MCP_APPLIED)
    return "; ".join(errors)


def _mcp_status(text):
    s = text.lower()
    if "auth" in s:
        return "needs_auth"
    if "pending" in s:
        return "pending"
    if "disabled" in s:
        return "disabled"
    if "fail" in s or "error" in s or "not connected" in s:
        return "failed"
    if "connected" in s:
        return "connected"
    return "unknown"


def parse_mcp_list(out, applied=(), user=()):
    """Servers from `claude mcp list`: "name: target (HTTP) - ✔ Connected"."""
    servers = []
    for line in out.splitlines():
        line = line.strip()
        if ": " not in line or " - " not in line or line.startswith("Checking"):
            continue
        name, rest = line.split(": ", 1)
        target, status = rest.rsplit(" - ", 1)
        transport = ""
        m = re.match(r"^(.*) \(([A-Za-z]+)\)$", target)
        if m:
            target, transport = m.group(1), m.group(2).lower()
        elif name == "chrome-devtools-local" or not re.match(r"^[a-z]+://", target):
            transport = "stdio"
        detail = status.lstrip("✔✓✗✘!⏸⚠ ").strip()
        source = ("stack" if name in applied else "plugin" if name.startswith("plugin:")
                  else "claude.ai" if name.startswith("claude.ai ") else "agent" if name in user else "project")
        servers.append({"name": name, "target": target, "transport": transport, "status": _mcp_status(detail),
                        "detail": detail, "source": source})
    return servers


# What a server's tool definitions weigh (#111): every running session sends
# them with each request until it defers them. The relay asks each HTTP server
# of the stack list for its tools once an hour and reports how many and how
# large their JSON is; stdio servers would have to be started, so they are not.
MCP_TOOLS_EVERY = 3600
_mcp_tools = {}  # name -> {"at", "key", "tools", "bytes"}


def _expand_env(v):
    return re.sub(r"\$\{([A-Za-z_][A-Za-z0-9_]*)\}", lambda m: os.environ.get(m.group(1), ""), v)


def _mcp_rpc(url, headers, body, session=None, timeout=15):
    """One MCP Streamable HTTP request; returns (the JSON-RPC answer or None, session id)."""
    h = {"Content-Type": "application/json", "Accept": "application/json, text/event-stream", **headers}
    if session:
        h["Mcp-Session-Id"] = session
    req = urllib.request.Request(url, data=json.dumps(body).encode(), headers=h, method="POST")
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        raw = resp.read(8 << 20).decode("utf-8", "replace")
        session = resp.headers.get("Mcp-Session-Id") or session
    raw = raw.strip()
    if not raw:
        return None, session
    if raw.startswith("{"):
        return json.loads(raw), session
    for event in raw.split("\n\n"):  # text/event-stream: the event that answers our id
        data = "\n".join(l[5:].lstrip() for l in event.splitlines() if l.startswith("data:"))
        if data:
            msg = json.loads(data)
            if isinstance(msg, dict) and msg.get("id") == body.get("id"):
                return msg, session
    return None, session


def mcp_tool_size(cfg):
    """(tools, bytes of their JSON) of an HTTP MCP server, or None."""
    url = cfg.get("url") or ""
    if cfg.get("type") != "http" or not url.startswith(("http://", "https://")):
        return None
    headers = {k: _expand_env(str(v)) for k, v in (cfg.get("headers") or {}).items()}
    init, session = _mcp_rpc(url, headers, {"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {
        "protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "marathon-relay", "version": "1"}}})
    if not init or "result" not in init:
        return None
    try:
        _mcp_rpc(url, headers, {"jsonrpc": "2.0", "method": "notifications/initialized"}, session)
    except (urllib.error.URLError, OSError, ValueError):
        pass
    tools, cursor = [], None
    for page in range(2, 22):
        params = {"cursor": cursor} if cursor else {}
        ans, session = _mcp_rpc(url, headers, {"jsonrpc": "2.0", "id": page, "method": "tools/list", "params": params}, session)
        res = (ans or {}).get("result") or {}
        tools += [t for t in res.get("tools") or [] if isinstance(t, dict)]
        cursor = res.get("nextCursor")
        if not cursor:
            break
    return len(tools), len(json.dumps(tools, separators=(",", ":")))


def mcp_tool_sizes(servers):
    """Add tools and toolBytes to the reported stack servers, measured at most hourly."""
    applied = _mcp_applied()
    for s in servers:
        cfg = applied.get(s["name"]) if s.get("source") == "stack" else None
        if not cfg or s.get("status") != "connected":
            continue
        key = json.dumps(cfg, sort_keys=True)
        known = _mcp_tools.get(s["name"])
        if not known or known["key"] != key or time.time() - known["at"] > MCP_TOOLS_EVERY:
            try:
                size = mcp_tool_size(cfg)
            except (urllib.error.URLError, OSError, ValueError) as e:
                print("mcp: tools of %s: %s" % (s["name"], e), file=sys.stderr, flush=True)
                size = None
            known = _mcp_tools[s["name"]] = {"at": time.time(), "key": key, "size": size}
        if known["size"]:
            s["tools"], s["toolBytes"] = known["size"]
    return servers


def mcp_report(sync_error=""):
    r = _claude("mcp", "list", timeout=180)
    body = {"agent": AGENT, "checkedAt": int(time.time()), "managed": os.path.exists(MCP_FILE) or os.path.exists(MCP_DEFAULT),
            "syncError": sync_error or "", "error": "" if r.returncode == 0 else (r.stderr or r.stdout).strip()[:300],
            "servers": mcp_tool_sizes(parse_mcp_list(r.stdout, _mcp_applied(), _user_mcps()))}
    call("POST", "/relay/mcp", body, timeout=20)


def mcp_remove(name):
    """Remove a server this agent added itself (not one of the stack list)."""
    if not name or name in _mcp_applied():
        return "%s comes from the stack MCP list; change it there" % (name or "the server")
    r = _claude("mcp", "remove", "-s", "user", name)
    if r.returncode != 0:
        return (r.stderr or r.stdout).strip()[:300] or "claude mcp remove failed"
    _mcp["event"].set()
    return None


def mcp_loop():
    last, sync_error = 0, ""
    while True:
        try:
            src = MCP_FILE if os.path.exists(MCP_FILE) else MCP_DEFAULT
            mtime = (src, os.path.getmtime(src)) if os.path.exists(src) else None
            changed = mtime != _mcp["mtime"]
            if changed:
                _mcp["mtime"] = mtime
                sync_error = mcp_sync() or ""
            if changed or _mcp["event"].is_set() or time.time() - last > MCP_CHECK_EVERY:
                _mcp["event"].clear()
                mcp_report(sync_error)
                last = time.time()
        except Exception as e:  # noqa: BLE001 - keep the loop alive whatever one pass hit
            print("mcp: %s" % e, file=sys.stderr, flush=True)
        _mcp["event"].wait(4)


# ---- the artifact library (broker/artifacts.go) ---------------------------------
# The claude.ai artifacts this agent's sessions publish, edit or read go to the
# broker, which keeps a local copy for the web UI's Artifacts page and for every
# agent. The relay reads each transcript's new lines, pairs the claude-artifacts
# tool calls with their answers and sends both; publish_files' files are read
# from this agent's disk. The broker ignores a call it has seen, so a resend
# (after a restart, or while an answer is still missing) changes nothing.
ARTIFACT_TOOL = re.compile(r"^mcp__[\w-]*artifact[\w-]*__(publish_version|publish_files|edit_version|"
                           r"read_artifact|get_artifact|list_artifacts)$")
ARTIFACT_STATE = os.path.join(os.path.expanduser("~"), ".claude", "stack-artifacts.json")
ARTIFACT_FILE_MAX = 16 << 20
ARTIFACT_BATCH_MAX = 40 << 20  # bytes of events per report (the broker takes 64 MiB)
ARTIFACT_EVERY = 10  # seconds between rounds


def artifact_files(inp):
    """publish_files' files as this agent sees them: [{as, data (base64)} or {as, error}]."""
    out, total = [], 0
    for f in (inp or {}).get("files") or []:
        if not isinstance(f, dict) or not isinstance(f.get("as"), str):
            continue
        path = f.get("path")
        item = {"as": f["as"]}
        try:
            if not isinstance(path, str) or not os.path.isabs(path):
                raise OSError("no absolute path")
            size = os.path.getsize(path)
            if size > ARTIFACT_FILE_MAX or total + size > ARTIFACT_BATCH_MAX:
                raise OSError("too large")
            with open(path, "rb") as fh:
                data = fh.read(ARTIFACT_FILE_MAX + 1)
            total += len(data)
            item["data"] = base64.b64encode(data).decode()
        except OSError as e:
            item["error"] = str(e)[:200]
        out.append(item)
    return out


def artifact_scan(path, start):
    """The artifact tool calls answered in a transcript after byte offset start:
    (events, offset to resume from). A call whose answer is not there yet keeps
    the offset at its line, so the next round sees it again."""
    with open(path, "rb") as fh:
        fh.seek(start)
        data = fh.read()
    end = data.rfind(b"\n") + 1  # complete lines only
    sid = os.path.basename(path)[:-len(".jsonl")]
    pending, events, pos = {}, [], start
    for raw in data[:end].splitlines(keepends=True):
        off, pos = pos, pos + len(raw)
        if b"artifact" not in raw and not any(k.encode() in raw for k in pending):
            continue
        try:
            d = json.loads(raw)
        except ValueError:
            continue
        msg = d.get("message") if isinstance(d, dict) and isinstance(d.get("message"), dict) else {}
        content = msg.get("content")
        for block in content if isinstance(content, list) else []:
            if not isinstance(block, dict):
                continue
            if block.get("type") == "tool_use":
                m = ARTIFACT_TOOL.match(block.get("name") or "")
                if m and block.get("id"):
                    pending[block["id"]] = (off, m.group(1), block.get("input") if isinstance(block.get("input"), dict) else {})
            elif block.get("type") == "tool_result" and block.get("tool_use_id") in pending:
                _, tool, inp = pending.pop(block["tool_use_id"])
                e = {"id": block["tool_use_id"], "tool": tool, "session": sid, "ts": d.get("timestamp") or "",
                     "input": inp, "result": _text_of(block.get("content")), "error": bool(block.get("is_error"))}
                if tool == "publish_files" and not e["error"]:
                    e["files"] = artifact_files(inp)
                events.append(e)
    resume = min([o for o, _, _ in pending.values()] or [start + end])
    return events, resume


def artifact_round(offsets):
    """Scans the transcripts that grew and reports their artifact calls; returns the new offsets."""
    account = (identity() or {}).get("email", "")
    for path in glob.iglob(os.path.join(CLAUDE_DIR, "projects", "**", "*.jsonl"), recursive=True):
        try:
            size = os.path.getsize(path)
            start = offsets.get(path, 0)
            if size < start:
                start = 0  # rewritten
            if size == start:
                continue
            events, resume = artifact_scan(path, start)
        except OSError:
            continue
        batch, used = [], 0
        for e in events + [None]:
            n = 0 if e is None else len(e["result"]) + sum(len(f.get("data", "")) for f in e.get("files", [])) + 4096
            if batch and (e is None or used + n > ARTIFACT_BATCH_MAX):
                call("POST", "/relay/artifacts", {"agent": AGENT, "account": account, "events": batch}, timeout=60)
                batch, used = [], 0
            if e is not None:
                batch.append(e)
                used += n
        offsets[path] = resume
    return offsets


def artifact_loop():
    try:
        with open(ARTIFACT_STATE) as fh:
            offsets = json.load(fh)
        if not isinstance(offsets, dict):
            offsets = {}
    except (OSError, ValueError):
        offsets = {}  # first run: every transcript from the start, so earlier artifacts come too
    while True:
        try:
            offsets = artifact_round(dict(offsets))
            tmp = ARTIFACT_STATE + ".tmp"
            with open(tmp, "w") as fh:
                json.dump(offsets, fh)
            os.replace(tmp, ARTIFACT_STATE)
        except (urllib.error.URLError, OSError, ValueError) as e:
            print("artifacts: %s" % e, file=sys.stderr, flush=True)
        time.sleep(ARTIFACT_EVERY)


def main():
    with _restart["lock"]:
        _restart["state"] = restart_start(restart_load(RESTART_FILE))
        restart_save(RESTART_FILE, _restart["state"])
    threading.Thread(target=report_activity, daemon=True).start()
    threading.Thread(target=report_usage, daemon=True).start()
    threading.Thread(target=mcp_loop, daemon=True).start()
    threading.Thread(target=artifact_loop, daemon=True).start()
    threading.Thread(target=temp_sweeper, daemon=True).start()
    print("stack-inbox-relay: agent %s, broker %s" % (AGENT, BASE), flush=True)
    while True:
        try:
            alive = ",".join(alive_claudes())
            status, d = call("GET", "/relay/next?agent=%s&alive=%s" % (AGENT, alive))
            if status != 200 or not d:
                continue
            pane, data = d.get("pane", ""), None
            if d.get("kind") == "start":
                pane, err = start_session(d.get("cwd", ""), d.get("text", ""), d.get("session", ""), d.get("team", ""),
                                          d.get("task", ""), d.get("worktree") or None, d.get("options"), d.get("title", ""))
            elif d.get("kind") == "dismiss_restarted":
                with _restart["lock"]:
                    # Forget: the session will not be resumed, so a spawned one's worktree can go.
                    forgotten = (_restart["state"].get("stopped") or {}).get(d.get("session", ""))
                    _restart["state"] = restart_dismiss(_restart["state"], d.get("session", ""))
                    restart_save(RESTART_FILE, _restart["state"])
                spawn_cleanup_later([forgotten] if forgotten and forgotten.get("task") else [])
                err = None
            elif d.get("kind") == "mcp_check":
                _mcp["event"].set()
                err = None
            elif d.get("kind") == "mcp_remove":
                err = mcp_remove(d.get("text", ""))
            elif d.get("kind") == "select":
                err = select_option(pane, d.get("proc", ""), d.get("text", ""))
            elif d.get("kind") == "interrupt":
                err = interrupt(pane, d.get("proc", ""))
            elif d.get("kind") == "end":
                err = end_session(pane, d.get("proc", ""))
            elif d.get("kind") == "rename":
                err = rename_session(d.get("session", ""), d.get("text", ""))
            elif d.get("kind") == "image":
                try:
                    data, err = chat_image(d.get("session", ""), d.get("text", ""))
                except OSError as e:
                    err = "could not read the transcript: %s" % e
            elif d.get("kind") == "upload":
                try:
                    data, err = save_upload(d.get("session", ""), d.get("text", ""), d.get("data", ""))
                except OSError as e:
                    err = "could not save the file: %s" % e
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
