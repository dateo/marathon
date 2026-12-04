#!/usr/bin/env python3
"""Claude Code PreToolUse hook on Bash: makes docker compose ask. Installed as
/usr/local/bin/stack-docker-ask-hook and wired up in
/etc/claude-code/managed-settings.json.

The managed settings allow Bash(docker:*) (the wrapper and docker-gate decide)
and ask for Bash(docker compose:*). Claude Code matches those rules against
the command text, so `docker  compose`, `docker "compose"`, `docker $C` and
the like match the allow rule and would run compose without a question; the
wrapper sees the same argv as for `docker compose` and cannot tell. This hook
looks at the text and returns "ask" (shown as a normal permission prompt, in
auto mode too) when the command:

- mentions compose in any case (docker-compose, sh -c '... compose ...'), except
  as a file name (compose.yaml, docker-compose.yml: "compose" followed by a dot
  and a name) or a setting's name (COMPOSE_FILE): reading, grepping or diffing
  the compose files does not ask;
- names docker by a path (/usr/bin/docker is the real CLI behind the wrapper);
- has the word docker anywhere with a next word that is not a plain word
  right after a single space: quotes, $, backticks, backslashes, braces, a
  tab or two spaces; or hands docker its arguments from stdin (xargs).

It is a text heuristic on top of the wrapper and leans towards asking. A
command that hides both docker and compose behind variables gets past it, as
before; docker-gate still asks before every build and new container.

Otherwise it prints nothing: no decision, the normal rules apply. It never
allows anything. Input it cannot read gets no decision either; Claude's own
rules still ask for whatever they do not allow.
"""
import json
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
            if not rest.startswith(" ") or rest.startswith("  ") or rest[1:2] in ("\t", ""):
                return True
            rest = rest[1:]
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
            if not PLAIN.match(rest):
                return True
            break
    return False


def mentions_compose(command):
    """compose in any case, but not in a file name or a COMPOSE_* setting."""
    for m in re.finditer(r"compose", command, re.IGNORECASE):
        after = command[m.end():]
        if re.match(r"\.[\w-]", after):
            continue  # compose.yaml, compose.docker.yaml, docker-compose.yml
        if m.group(0) == "COMPOSE" and re.match(r"_[A-Z]", after):
            continue  # COMPOSE_FILE, COMPOSE_PROFILES
        return True
    return False


def needs_ask(command):
    if mentions_compose(command):
        return True
    if DOCKER_PATH.search(command):
        return True
    return odd_docker(command)


def main():
    try:
        payload = json.load(sys.stdin)
        command = payload["tool_input"]["command"]
    except Exception:
        return 0
    if not isinstance(command, str) or not needs_ask(command):
        return 0
    json.dump({"hookSpecificOutput": {
        "hookEventName": "PreToolUse",
        "permissionDecision": "ask",
        "permissionDecisionReason": REASON,
    }}, sys.stdout)
    return 0


if __name__ == "__main__":
    sys.exit(main())
