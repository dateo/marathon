"""agents/turn-mcp.py, the agents' `marathon` MCP server: report_turn over stdio,
registered for every agent and allowed without a prompt."""
import json
import pathlib
import subprocess
import sys
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[1]
SERVER = ROOT / "agents" / "turn-mcp.py"


def session(*messages):
    """Sends JSON-RPC messages over stdio; returns the responses by id."""
    data = "".join(json.dumps(m) + "\n" for m in messages)
    out = subprocess.run([sys.executable, "-I", str(SERVER)], input=data, capture_output=True, text=True,
                         timeout=10, check=True).stdout
    return {r["id"]: r for r in map(json.loads, out.splitlines())}


def call(mid, args):
    return {"jsonrpc": "2.0", "id": mid, "method": "tools/call", "params": {"name": "report_turn", "arguments": args}}


class TurnMCPTest(unittest.TestCase):
    def test_handshake_and_tool_list(self):
        res = session(
            {"jsonrpc": "2.0", "id": 1, "method": "initialize",
             "params": {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "t", "version": "1"}}},
            {"jsonrpc": "2.0", "method": "notifications/initialized"},
            {"jsonrpc": "2.0", "id": 2, "method": "tools/list"},
            {"jsonrpc": "2.0", "id": 3, "method": "nope"})
        init = res[1]["result"]
        self.assertEqual(init["protocolVersion"], "2025-06-18")
        self.assertEqual(init["serverInfo"]["name"], "marathon")
        self.assertIn("report_turn", init["instructions"])
        tools = res[2]["result"]["tools"]
        self.assertEqual([t["name"] for t in tools], ["report_turn"])
        self.assertEqual(tools[0]["inputSchema"]["required"], ["summary"])
        self.assertEqual(res[3]["error"]["code"], -32601)
        self.assertEqual(len(res), 3)  # no answer to the notification

    def test_report_is_checked(self):
        good = {"summary": "Fixed it", "open_points": [
            {"question": "Open a PR?", "options": ["yes", "no"]}, {"question": "Which port?"}]}
        res = session(call(1, good), call(2, {"summary": "a\nb"}), call(3, {"summary": "ok", "open_points": [
            {"question": "Pick?", "options": ["only one"]}]}), call(4, {"open_points": []}))
        self.assertNotIn("isError", res[1]["result"])
        for mid in (2, 3, 4):
            self.assertTrue(res[mid]["result"]["isError"], res[mid])

    def test_every_agent_has_it_without_a_prompt(self):
        bootstrap = (ROOT / "agents/bootstrap.mjs").read_text()
        self.assertIn("mcps.marathon = { type: 'stdio', command: 'stack-turn-mcp' }", bootstrap)
        settings = json.loads((ROOT / "agents/managed-settings.json").read_text())
        self.assertIn("mcp__marathon__report_turn", settings["permissions"]["allow"])
        dockerfile = (ROOT / "agents/Dockerfile").read_text()
        self.assertIn("COPY agents/turn-mcp.py /usr/local/bin/stack-turn-mcp", dockerfile)
        self.assertIn("report_turn", (ROOT / "agents/managed-CLAUDE.md").read_text())


if __name__ == "__main__":
    unittest.main()
