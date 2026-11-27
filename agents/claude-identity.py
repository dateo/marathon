#!/usr/bin/env python3
"""Best-effort display label only; never reads OAuth credentials or tokens."""
import argparse
import json
import os
from pathlib import Path
import re


# Dark, saturated backgrounds for the tmux toolbar. Every entry keeps at least
# a 7:1 (WCAG AAA) contrast ratio against white text, and the hues stay far
# enough apart that five agents side by side remain tellable at a glance.
AGENT_COLORS = (
    "#28598A",  # agent-1 blue
    "#6F37BE",  # agent-2 violet
    "#962C73",  # agent-3 magenta
    "#7E4A25",  # agent-4 amber
    "#1D6340",  # agent-5 green
)
AGENT_FOREGROUND = "#FFFFFF"


def color(agent):
    """Map an agent id onto a toolbar colour; ids outside 1-5 wrap around."""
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
    return {"agent": agent, "label": label, "email": email, "organization": org, "mode": mode,
            "color": color(agent), "foreground": AGENT_FOREGROUND}


def main():
    p = argparse.ArgumentParser(description="Show Claude profile label without exposing tokens")
    p.add_argument("--tmux", action="store_true", help="Print tmux status-left")
    p.add_argument("--color", action="store_true",
                   help="Print the agent's tmux toolbar colour (dark, white-text safe)")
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
