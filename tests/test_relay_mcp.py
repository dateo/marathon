"""The relay's MCP handling: parsing `claude mcp list` and applying the stack list."""
import importlib.util
import json
import os
import pathlib
import tempfile
import types
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[1]


def dump(path, obj):
    with open(path, "w") as f:
        json.dump(obj, f)


def load_relay(home):
    os.environ.update({"HOME": home, "STACK_AGENT_NAME": "claude-7", "BROKER_HOOK_TOKEN": "claude-7.test"})
    spec = importlib.util.spec_from_file_location("relay", ROOT / "agents" / "inbox-relay.py")
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


LIST = """Checking MCP server health…

claude.ai Claude Docs: https://api.anthropic.com/v1/pages/mcp - ✔ Connected
gitlab: http://gitlab-mcp:8000/mcp (HTTP) - ✔ Connected
cgc-mcp: https://cgc.example/sse (SSE) - ✗ Failed to connect
chrome-devtools-local: chrome-devtools-mcp --headless --isolated - ✔ Connected
playwright: http://playwright-mcp:8931/mcp (HTTP) - ! Needs authentication
mine: python3 -m my_server - ✔ Connected
plugin:shared-browser-tools:playwright: http://playwright-mcp:8931/mcp (HTTP) - ✔ Connected
"""


class ParseTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.relay = load_relay(self.tmp.name)

    def tearDown(self):
        self.tmp.cleanup()

    def test_parse(self):
        got = {s["name"]: s for s in self.relay.parse_mcp_list(LIST, applied={"gitlab", "cgc-mcp", "playwright"}, user={"mine"})}
        self.assertEqual(set(got), {"claude.ai Claude Docs", "gitlab", "cgc-mcp", "chrome-devtools-local", "playwright", "mine",
                                    "plugin:shared-browser-tools:playwright"})
        self.assertEqual((got["gitlab"]["status"], got["gitlab"]["transport"], got["gitlab"]["source"]), ("connected", "http", "stack"))
        self.assertEqual((got["cgc-mcp"]["status"], got["cgc-mcp"]["detail"]), ("failed", "Failed to connect"))
        self.assertEqual(got["playwright"]["status"], "needs_auth")
        self.assertEqual((got["chrome-devtools-local"]["transport"], got["chrome-devtools-local"]["target"]),
                         ("stdio", "chrome-devtools-mcp --headless --isolated"))
        self.assertEqual(got["mine"]["source"], "agent")
        self.assertEqual(got["claude.ai Claude Docs"]["source"], "claude.ai")
        self.assertEqual(got["plugin:shared-browser-tools:playwright"]["source"], "plugin")


class SyncTest(unittest.TestCase):
    """mcp_sync with a fake `claude mcp` CLI that edits ~/.claude.json like the real one."""

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.home = self.tmp.name
        os.makedirs(os.path.join(self.home, ".claude"))
        self.relay = load_relay(self.home)
        self.cfg = os.path.join(self.home, ".claude.json")
        self.stack = os.path.join(self.home, "mcp-servers.json")
        self.relay.MCP_FILE = self.stack
        # Not the host's default list: inside an agent, /etc/claude-stack has one.
        self.relay.MCP_DEFAULT = os.path.join(self.home, "mcp-servers.default.json")
        self.relay.MCP_APPLIED = os.path.join(self.home, ".claude", "stack-mcp-applied.json")
        self.calls = []

        def fake(*args, timeout=60):
            self.calls.append(args)
            with open(self.cfg) as f:
                data = json.load(f)
            if args[:2] == ("mcp", "add-json"):
                data.setdefault("mcpServers", {})[args[4]] = json.loads(args[5])
            elif args[:2] == ("mcp", "remove"):
                data.get("mcpServers", {}).pop(args[4], None)
            dump(self.cfg, data)
            return types.SimpleNamespace(returncode=0, stdout="", stderr="")

        self.relay._claude = fake

    def tearDown(self):
        self.tmp.cleanup()

    def write(self, user, servers):
        dump(self.cfg, {"numStartups": 3, "mcpServers": user})
        dump(self.stack, {"servers": servers})

    def user(self):
        with open(self.cfg) as f:
            return json.load(f)["mcpServers"]

    def test_apply_adopt_remove(self):
        stack = {"type": "http", "url": "http://session-broker:8790/mcp", "headers": {"X-Agent": "{{agent}}"}}
        self.write({"stack": {"type": "http", "url": "http://session-broker:8790/mcp", "headers": {"X-Agent": "claude-7"}},
                    "mine": {"type": "stdio", "command": "x"},
                    "cgc-mcp": {"type": "sse", "url": "https://resolved/sse"}},
                   [{"name": "stack", "enabled": True, "config": stack},
                    {"name": "cgc-mcp", "enabled": True, "config": {"type": "sse", "url": "${CGC_MCP_URL}"}},
                    {"name": "gitlab", "enabled": True, "config": {"type": "http", "url": "http://gitlab-mcp:8000/mcp"}},
                    {"name": "off", "enabled": False, "config": {"type": "http", "url": "http://off/mcp"}}])
        self.assertEqual(self.relay.mcp_sync(), "")
        u = self.user()
        self.assertEqual(u["stack"]["headers"]["X-Agent"], "claude-7")       # adopted unchanged: no CLI call for it
        self.assertNotIn(("mcp", "remove", "-s", "user", "stack"), self.calls)
        self.assertEqual(u["cgc-mcp"]["url"], "${CGC_MCP_URL}")             # replaced by the list's version
        self.assertIn("gitlab", u)
        self.assertNotIn("off", u)                                           # disabled: not added
        self.assertEqual(u["mine"], {"type": "stdio", "command": "x"})       # the agent's own server stays
        with open(self.cfg) as f:
            self.assertEqual(json.load(f)["numStartups"], 3)

        # gitlab leaves the list: removed; "mine" is still not touched.
        dump(self.stack, {"servers": [{"name": "stack", "enabled": True, "config": stack}]})
        self.assertEqual(self.relay.mcp_sync(), "")
        u = self.user()
        self.assertNotIn("gitlab", u)
        self.assertNotIn("cgc-mcp", u)
        self.assertIn("mine", u)
        self.assertIsNotNone(self.relay.mcp_remove("stack"))                 # list servers are changed in the list
        self.assertIsNone(self.relay.mcp_remove("mine"))
        self.assertNotIn("mine", self.user())

    def test_default_list_without_own_list(self):
        dump(self.cfg, {"mcpServers": {}})
        default = os.path.join(self.home, "mcp-servers.default.json")
        dump(default, {"servers": [{"name": "gitlab", "enabled": True, "config": {"type": "http", "url": "http://gitlab-mcp:8000/mcp"}}]})
        self.relay.MCP_DEFAULT = default
        self.assertEqual(self.relay.mcp_sync(), "")
        self.assertIn("gitlab", self.user())

    def test_builtin_marathon_server(self):
        """report_turn's server is applied whatever the list says, unless the list names it."""
        self.write({}, [{"name": "gitlab", "enabled": True, "config": {"type": "http", "url": "http://gitlab-mcp:8000/mcp"}}])
        self.assertEqual(self.relay.mcp_sync(), "")
        self.assertEqual(self.user()["marathon"], {"type": "stdio", "command": "stack-turn-mcp"})
        self.assertIsNotNone(self.relay.mcp_remove("marathon"))  # not the agent's own: it comes with the stack

        dump(self.stack, {"servers": [{"name": "marathon", "enabled": False, "config": {}}]})
        self.assertEqual(self.relay.mcp_sync(), "")
        self.assertNotIn("marathon", self.user())                 # switched off in the list

    def test_no_list_means_unmanaged(self):
        dump(self.cfg, {"mcpServers": {}})
        self.assertIsNone(self.relay.mcp_sync())
        self.assertEqual(self.calls, [])


if __name__ == "__main__":
    unittest.main()
