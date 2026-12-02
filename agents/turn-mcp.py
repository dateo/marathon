#!/usr/bin/env python3
"""The stack's `marathon` MCP server (stdio, in every agent): report_turn.

Claude calls report_turn just before it ends a turn, with a one-line summary and
the points still open, each with its one-tap options. The tool itself only
checks the arguments and confirms; the broker reads them from the PostToolUse
hook (stack-inbox-hook) and builds the finished turn's inbox item from them
instead of parsing the "Still open:" list out of the reply. It needs no network,
so local-model agents have it too.
"""
import json
import sys

PROTOCOL = "2025-06-18"
MAX_SUMMARY = 180
MAX_POINTS = 10
MAX_OPTIONS = 6

INSTRUCTIONS = (
    "Before you end a turn, call report_turn once with a one-line summary of the turn and the points "
    "still open for the user (each one question, with one-tap options when it is a yes/no question "
    "or a choice). The user often answers from a phone. Then write your reply as usual, including "
    "the Still open list, for readers of the terminal and the chat."
)

TOOL = {
    "name": "report_turn",
    "title": "Report the end of a turn",
    "description": (
        "Call once, just before you end your turn, so the stack inbox and the phone show this turn properly. "
        "summary: one line (up to 180 characters) saying what you did or found, readable as a push notification. "
        "open_points: what still needs a decision or input from the user, one short question each; "
        "options: the one-tap answers for a yes/no question ([\"yes\", \"no\"]) or a choice (2 to 6 short options); "
        "leave options out for a free-text answer. An empty list means nothing is open. "
        "Keep the Still open list in your reply too: the terminal and the chat show the text."
    ),
    "inputSchema": {
        "type": "object",
        "properties": {
            "summary": {"type": "string", "maxLength": MAX_SUMMARY,
                        "description": "One line: what this turn did or found."},
            "open_points": {
                "type": "array", "maxItems": MAX_POINTS,
                "items": {
                    "type": "object",
                    "properties": {
                        "question": {"type": "string", "description": "One short question or decision."},
                        "options": {"type": "array", "items": {"type": "string"}, "minItems": 2,
                                    "maxItems": MAX_OPTIONS,
                                    "description": "One-tap answers, for example [\"yes\", \"no\"]."},
                    },
                    "required": ["question"],
                    "additionalProperties": False,
                },
            },
        },
        "required": ["summary"],
        "additionalProperties": False,
    },
    "annotations": {"readOnlyHint": True, "openWorldHint": False},
}


def check(args):
    """An error text for arguments the inbox cannot show, else None."""
    if not isinstance(args, dict):
        return "arguments must be an object"
    summary = args.get("summary")
    if not isinstance(summary, str) or not summary.strip():
        return "summary must be a non-empty string"
    if "\n" in summary.strip():
        return "summary must be one line"
    if len(summary) > MAX_SUMMARY:
        return "summary must be at most %d characters" % MAX_SUMMARY
    points = args.get("open_points", [])
    if not isinstance(points, list) or len(points) > MAX_POINTS:
        return "open_points must be a list of at most %d points" % MAX_POINTS
    for i, p in enumerate(points, 1):
        if not isinstance(p, dict) or not isinstance(p.get("question"), str) or not p["question"].strip():
            return "open point %d needs a question" % i
        opts = p.get("options")
        if opts is None:
            continue
        if not isinstance(opts, list) or not 2 <= len(opts) <= MAX_OPTIONS or \
                not all(isinstance(o, str) and o.strip() for o in opts):
            return "open point %d: options must be 2 to %d non-empty strings" % (i, MAX_OPTIONS)
    return None


def handle(msg):
    """The response to one JSON-RPC message, or None for a notification."""
    method, mid = msg.get("method"), msg.get("id")
    if mid is None:
        return None
    if method == "initialize":
        version = (msg.get("params") or {}).get("protocolVersion") or PROTOCOL
        result = {"protocolVersion": version, "capabilities": {"tools": {}},
                  "serverInfo": {"name": "marathon", "version": "1.0.0"}, "instructions": INSTRUCTIONS}
    elif method == "ping":
        result = {}
    elif method == "tools/list":
        result = {"tools": [TOOL]}
    elif method == "tools/call":
        params = msg.get("params") or {}
        if params.get("name") != TOOL["name"]:
            return {"jsonrpc": "2.0", "id": mid, "error": {"code": -32602, "message": "unknown tool"}}
        err = check(params.get("arguments"))
        if err:
            result = {"content": [{"type": "text", "text": err}], "isError": True}
        else:
            result = {"content": [{"type": "text", "text": "Reported. Now write your reply to the user."}]}
    else:
        return {"jsonrpc": "2.0", "id": mid, "error": {"code": -32601, "message": "method not found"}}
    return {"jsonrpc": "2.0", "id": mid, "result": result}


def main():
    for line in sys.stdin:
        line = line.strip()
        if not line:
            continue
        try:
            msg = json.loads(line)
        except ValueError:
            out = {"jsonrpc": "2.0", "id": None, "error": {"code": -32700, "message": "parse error"}}
        else:
            out = handle(msg) if isinstance(msg, dict) else None
        if out is not None:
            sys.stdout.write(json.dumps(out) + "\n")
            sys.stdout.flush()
    return 0


if __name__ == "__main__":
    sys.exit(main())
