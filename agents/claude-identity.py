#!/usr/bin/env python3
"""Best-effort display label only; never reads OAuth credentials or tokens."""
import argparse
import json
import os
from pathlib import Path
import re


# tmux toolbar backgrounds: the dateo Design System's chart-1 ... chart-5 (dark
# theme values), the same agent colours stackctl and the web inbox use. Text on
# them is brand-ink (#0A1222); every pair reaches at least 6.3:1.
AGENT_COLORS = (
    "#5C95F2",  # agent-1 chart-1 blue
    "#3CC7B4",  # agent-2 chart-2 teal
    "#F0A536",  # agent-3 chart-3 amber
    "#E27AB8",  # agent-4 chart-4 pink
    "#8FA0F0",  # agent-5 chart-5 periwinkle
)
# The local-model agents (agent-local-N) follow the five: chart-6 ... chart-8.
LOCAL_AGENT_COLORS = (
    "#93C45A",  # agent-local-1 chart-6 green
    "#EE8C70",  # agent-local-2 chart-7 coral
    "#9AA6B8",  # agent-local-3 chart-8 grey
)
AGENT_FOREGROUND = "#0A1222"


def color(agent):
    """Map an agent id onto a toolbar colour; ids outside 1-5 wrap around."""
    local = re.search(r"local-(\d+)\s*$", str(agent or ""))
    if local:
        return LOCAL_AGENT_COLORS[(int(local.group(1)) - 1) % len(LOCAL_AGENT_COLORS)]
    match = re.search(r"(\d+)\s*$", str(agent or ""))
    index = int(match.group(1)) - 1 if match else sum(str(agent or "").encode())
    return AGENT_COLORS[index % len(AGENT_COLORS)]


def clean(text):
    # Prevent control characters, tmux escapes and terminal title injection.
    return re.sub(r"[^a-zA-Z0-9@._+ -]", "", str(text or "")).strip()[:72]


def identity(home=None, environ=None):
    env = environ if environ is not None else os.environ
    home = Path(home or env.get("HOME", "/home/node"))
    agent = clean(env.get("AGENT_ID", "claude")) or "claude"
    alias = clean(env.get("AGENT_FALLBACK_LABEL", "")) or agent
    mode = env.get("AGENT_DISPLAY_MODE", "email").lower()
    profile = {}
    try:
        data = json.loads((home / ".claude.json").read_text())
        if isinstance(data, dict):
            profile = data.get("oauthAccount") or {}
    except (FileNotFoundError, OSError, ValueError):
        pass
    if not isinstance(profile, dict):
        profile = {}
    email = clean(profile.get("emailAddress", ""))
    org = clean(profile.get("organizationName", ""))
    if mode == "manual":
        label = alias
    elif mode == "localpart":
        label = email.split("@", 1)[0] if email else alias
    elif mode == "organization":
        label = org or email or alias
    else:
        label = email or alias
    return {"agent": agent, "label": label, "alias": alias, "email": email, "organization": org, "mode": mode,
            "color": color(agent), "foreground": AGENT_FOREGROUND}


def main():
    p = argparse.ArgumentParser(description="Show Claude profile label without exposing tokens")
    p.add_argument("--tmux", action="store_true", help="Print tmux status-left")
    p.add_argument("--color", action="store_true",
                   help="Print the agent's tmux toolbar colour (design system chart-N)")
    p.add_argument("--tmux-style", action="store_true",
                   help="Print the whole tmux status-style string for this agent")
    p.add_argument("--json", action="store_true", help="Print non-secret identity metadata")
    args = p.parse_args()
    data = identity()
    if args.json:
        print(json.dumps(data))
    elif args.tmux_style:
        print(f"bg={data['color']},fg={data['foreground']}")
    elif args.color:
        print(data["color"])
    elif args.tmux:
        print(f"{data['agent']} | {data['label']}")
    else:
        print(data["label"])


if __name__ == "__main__":
    main()
