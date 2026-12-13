#!/usr/bin/env python3
"""Claude Code PreToolUse hook on Bash: makes docker compose ask. Installed as
/usr/local/bin/stack-docker-ask-hook and wired up in
/etc/claude-code/managed-settings.json.

context-mode's ctx_execute and ctx_batch run code through the plugin's MCP
server, past the Bash rules; the hook reads their code (ctx_execute's in any
language, ctx_batch's commands) the same way.

The managed settings allow Bash(docker:*) (the wrapper and docker-gate decide)
and ask for Bash(docker compose:*). Claude Code matches those rules against
the command text, so `docker  compose`, `docker "compose"`, `docker $C` and
the like match the allow rule and would run compose without a question; the
wrapper sees the same argv as for `docker compose` and cannot tell. This hook
looks at the text and returns "ask" (shown as a normal permission prompt, in
auto mode too) when the command:

- mentions compose in any case as a word of its own, or docker-compose
  (docker compose, sh -c '... compose ...', C=compose, {compose,}); inside a
  longer name it does not count: compose.yaml, compose*.yaml,
  docker-compose.yml, COMPOSE_FILE, a branch fix/docker-ask-compose-files;
- names docker by a path (/usr/bin/docker is the real CLI behind the wrapper);
- has the word docker anywhere with a next word that is not a plain word
  right after a single space: quotes, $, backticks, backslashes, braces, a
  tab or two spaces; or hands docker its arguments from stdin (xargs). docker
  on its own (`-- docker | head`, `command -v docker &&`) and docker before a
  path (`ls docker docker/*`: no subcommand has a slash) are fine.

The body of a quoted heredoc (<<'EOF') that cat, tee, git, python or node
reads as data is left out (a commit message, a script on stdin): the shell
expands nothing in it. Piped on (<<'EOF' | sh), read by any other program,
or in a command that names a shell, eval or source anywhere, it counts like
the rest of the command.

It is a text heuristic on top of the wrapper and leans towards asking. A
command that hides both docker and compose behind variables gets past it, as
before; docker-gate still asks before every build and new container.

Otherwise it prints nothing: no decision, the normal rules apply. It never
allows anything. Input it cannot read gets no decision either; Claude's own
rules still ask for whatever they do not allow.
"""
import json
import os
import re
import sys

REASON = ("docker compose (or a docker command this hook cannot read plainly) "
          "asks first: Compose can run local programs and read local files.")

# docker as a word of its own (not docker-gate, docker.io, /x/docker).
DOCKER = re.compile(r"(?<![\w./-])docker(?![\w./-])")
# docker named by a path: /usr/bin/docker, /bin/docker, ./docker, ...
DOCKER_PATH = re.compile(r"/+(?:\.?/+)*docker(?![\w.-])")
# What may end a command in front of docker.
STARTERS = set(";&|(`{!\n\"'")
# Words that run the next word as a command.
PREFIXES = {"env", "command", "exec", "builtin", "sudo", "nohup", "time", "nice",
            "then", "do", "else", "xargs", "parallel", "timeout", "stdbuf"}
# Global docker options that take a value.
VALUED = {"-l", "--log-level", "-H", "--host", "-c", "--context", "--config"}
# A plain subcommand word, ended by a space, the end, or a shell operator.
PLAIN = re.compile(r"[a-z][a-z0-9-]*(?=$|[ ;&|)\n])")
# Expansion and quoting characters: a word with any of them is not literal.
EXPANDS = re.compile(r"[$`'\"\\{]")
# A quoted heredoc: its body is literal text.
QUOTED_HEREDOC = re.compile(r"<<-?[ \t]*(?:'(\w+)'|\"(\w+)\"|\\(\w+))")
# Programs that read a heredoc as data, not as shell commands.
DATA_READERS = {"cat", "tee", "git", "python", "python3", "node"}
# A shell anywhere in the command could get a heredoc's text in the end
# ((cat <<'EOF' ...) | sh, tee >(bash)): then every heredoc counts.
SHELL = re.compile(r"(?<![\w./-])(?:sh|bash|zsh|dash|ksh|ash|mksh|busybox|eval|source)(?![\w.-])"
                   r"|(?:^|[;&|(]\s*)\.\s", re.M)


def without_data_heredocs(command):
    """The command without the bodies of quoted heredocs that a data reader
    takes on stdin (cat > file <<'EOF', python3 - <<'EOF', git commit -F -)."""
    if SHELL.search(command):
        return command
    out, pos = [], 0
    while True:
        m = QUOTED_HEREDOC.search(command, pos)
        line_end = command.find("\n", m.end()) if m else -1
        if line_end < 0:
            return "".join(out) + command[pos:]
        delim = m.group(1) or m.group(2) or m.group(3)
        start = max(command.rfind(c, 0, m.start()) for c in ";&|(\n") + 1
        words = [w for w in command[start:m.start()].split() if not re.match(r"\w+=", w)]
        reader = os.path.basename(words[0]) if words else ""
        end = re.compile(r"^\t*" + re.escape(delim) + r"$", re.M).search(command, line_end + 1)
        out.append(command[pos:line_end + 1])
        if reader in DATA_READERS and "|" not in command[m.end():line_end] and end:
            pos = end.start()  # skip the body, keep the delimiter line
        else:
            pos = line_end + 1


def in_command_position(before):
    """Where docker starts a command: after the start, an operator, a quote,
    or prefix words (env X=1, command, xargs -0, ...). Returns (yes, xargs)."""
    words = before.rstrip(" \t").split(" ")
    xargs = False
    while words and words[-1]:
        word = words[-1].strip("\t")
        if word in PREFIXES:
            xargs = xargs or word in ("xargs", "parallel")
        elif not (word.startswith("-") or "=" in word or word.isdigit() or
                  (xargs and word.startswith("{"))):
            break
        words.pop()
    rest = " ".join(words).rstrip(" \t")
    return (not rest or rest[-1] in STARTERS or rest.endswith("$(")), xargs


def odd_docker(command):
    """True when a docker command's subcommand is not a plain literal."""
    for m in DOCKER.finditer(command):
        # Every docker word counts as a command: Claude Code also matches
        # the commands inside if/while/case bodies and behind wrappers
        # (timeout -s KILL 5, stdbuf -o L, redirects), which this hook does
        # not try to parse.
        # xargs or parallel anywhere before it (also with option values in
        # between, as in xargs -a FILE docker) hands docker unseen arguments.
        _, xargs = in_command_position(command[:m.start()])
        if xargs or re.search(r"(?<![\w./-])(?:xargs|parallel)(?![\w.-])", command[:m.start()]):
            return True
        rest = command[m.end():]
        while True:
            if rest == "" or rest[0] in ";&|)\n":
                break  # docker on its own
            if not rest.startswith(" ") or rest.startswith("  ") or rest[1:2] == "\t":
                return True
            rest = rest[1:]
            if rest == "" or rest[0] in ";&|)\n":
                break  # docker on its own: `-- docker | head`, `command -v docker &&`
            word = re.match(r"[^ \t\n;&|)]*", rest).group(0)
            if word.startswith("-"):
                if re.search(r"[$`'\"\\{]", word):
                    return True
                rest = rest[len(word):]
                if word in VALUED:
                    if not rest.startswith(" ") or rest.startswith("  "):
                        return True
                    value = re.match(r" [^ \t\n;&|)]*", rest).group(0)
                    if re.search(r"[$`'\"\\{]", value):
                        return True
                    rest = rest[len(value):]
                continue
            if "/" in word and not EXPANDS.search(word):
                break  # a path, not a subcommand: `ls docker docker/*`
            if not PLAIN.match(rest):
                return True
            break
    return False


def mentions_compose(command):
    """compose (or docker-compose) as a word of its own, in any case."""
    for m in re.finditer(r"[\w.*?-]*compose[\w.*?-]*", command, re.IGNORECASE):
        if m.group(0).lower() in ("compose", "docker-compose"):
            return True
    return False


def needs_ask(command):
    command = without_data_heredocs(command)
    if mentions_compose(command):
        return True
    if DOCKER_PATH.search(command):
        return True
    return odd_docker(command)


def code_of(tool_input):
    """The code a tool runs: Bash's command, ctx_execute's code, ctx_batch's
    commands."""
    found = [tool_input.get("command"), tool_input.get("code")]
    if isinstance(tool_input.get("commands"), list):
        found += tool_input["commands"]
    return [c for c in found if isinstance(c, str)]


def main():
    try:
        payload = json.load(sys.stdin)
        code = code_of(payload["tool_input"])
    except Exception:
        return 0
    if not any(needs_ask(c) for c in code):
        return 0
    json.dump({"hookSpecificOutput": {
        "hookEventName": "PreToolUse",
        "permissionDecision": "ask",
        "permissionDecisionReason": REASON,
    }}, sys.stdout)
    return 0


if __name__ == "__main__":
    sys.exit(main())
