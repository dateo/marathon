#!/usr/bin/env python3
"""Claude Code hook: hands the hook payload to the session broker and prints its
decision. Installed as /usr/local/bin/stack-inbox-hook and wired up in
/etc/claude-code/managed-settings.json.

Blocking events (permission prompts, AskUserQuestion) wait for the decision.
The terminal dialog stays usable meanwhile; Claude does not stop the hook when
it is answered there, so the broker releases it on the session's next
PostToolUse/Stop/StopFailure/UserPromptSubmit, and the hook also exits if Claude goes away.
If the broker is unreachable the hook prints nothing, which means "no
decision": Claude simply asks in the terminal as usual.
"""
import json
import os
import shutil
import socket
import sys
import threading
import urllib.request

BLOCKING = {"PermissionRequest", "PreToolUse"}


def phei_owns_prompts():
    """True when a real phei with a token answers permission prompts and
    AskUserQuestion: its `phei hook` runs on the same events, and one owner per
    prompt avoids two channels racing for it. Without phei (the placeholder is a
    shell script, phei itself a binary) or without a token, the stack inbox
    answers them, as before phei."""
    if not os.environ.get("PHEI_TOKEN"):
        return False
    path = shutil.which("phei")
    if not path:
        return False
    try:
        with open(path, "rb") as f:
            return f.read(4) == b"\x7fELF"
    except OSError:
        return False


def stat(pid):
    with open("/proc/%d/stat" % pid) as f:
        s = f.read()
    rest = s[s.rindex(")") + 2:].split()
    return s[s.index("(") + 1:s.rindex(")")], int(rest[1]), rest[19]  # comm, ppid, starttime


def claude_proc():
    """'pid:starttime' of the Claude process that runs this hook (via sh -c)."""
    try:
        pid = os.getppid()
        comm, ppid, start = stat(pid)
        if comm in ("sh", "bash", "dash"):
            pid = ppid
            comm, ppid, start = stat(pid)
        return "%d:%s" % (pid, start)
    except (OSError, ValueError, IndexError):
        return ""


def background_shells(proc):
    """How many Bash commands Claude still runs in the background (run_in_background).
    Claude Code starts every Bash command as its child shell from its shell snapshot;
    at Stop the foreground ones are done, so the ones left are background shells."""
    try:
        pid = int(proc.split(":")[0])
    except ValueError:
        return 0
    n = 0
    for d in os.listdir("/proc"):
        if not d.isdigit() or int(d) == os.getppid():
            continue
        try:
            if stat(int(d))[1] != pid:
                continue
            with open("/proc/%s/cmdline" % d, "rb") as f:
                if b"/shell-snapshots/" in f.read():
                    n += 1
        except (OSError, ValueError, IndexError):
            continue
    return n


def main():
    data = sys.stdin.buffer.read()
    try:
        event = json.loads(data).get("hook_event_name", "")
    except ValueError:
        return 0
    if event in BLOCKING and phei_owns_prompts():
        return 0
    url =os.environ.get("STACK_INBOX_URL", "http://session-broker:8790").rstrip("/") + "/hook"
    proc = claude_proc()
    headers = {
        "Content-Type": "application/json",
        "Authorization": "Bearer " + os.environ.get("BROKER_HOOK_TOKEN", ""),
        "X-Agent": os.environ.get("STACK_AGENT_NAME") or socket.gethostname(),
        "X-Tmux-Pane": os.environ.get("TMUX_PANE", ""),
        "X-Claude-Proc": proc,
    }
    if event in ("Stop", "StopFailure"):
        headers["X-Background-Shells"] = str(background_shells(proc))
    if os.environ.get("PHEI_TASK"):
        # A session a team leader spawned answers to the leader, not the user.
        headers["X-Phei-Task"] = os.environ["PHEI_TASK"]
    req = urllib.request.Request(url, data=data, method="POST", headers=headers)
    timeout = 3700 if event in BLOCKING else 5
    result = {}

    def request():
        try:
            with urllib.request.urlopen(req, timeout=timeout) as resp:
                result["out"] = resp.read().strip()
        except Exception:  # noqa: BLE001 - never break Claude because the inbox is down
            result["out"] = b""

    t = threading.Thread(target=request, daemon=True)
    t.start()
    parent = os.getppid()
    while t.is_alive():
        t.join(0.5)
        if os.getppid() != parent:  # Claude (or its shell) is gone: stop waiting
            os._exit(0)
    out = result.get("out", b"")
    if out and out != b"{}":
        sys.stdout.buffer.write(out)
    return 0


if __name__ == "__main__":
    sys.exit(main())
