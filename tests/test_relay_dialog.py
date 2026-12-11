"""The relay's detection of Claude Code's startup questions (trust this folder, …)."""
import importlib.util
import os
import pathlib
import tempfile
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[1]

TRUST = """────────────────────────────────────────────────────────────────────────────────────────
 Accessing workspace:

 /home/dev/src/github.com/example/testudo

 Quick safety check: Is this a project you created or one you trust? (Like your own code, a well-known open source project, or work from your team). If not, take a moment to review what's in this
 folder first.

 Claude Code'll be able to read, edit, and execute files here.

 ⚠ This folder pre-approves 40 tool permissions in .claude/settings.json and .claude/settings.local.json:
   mcp__plugin_context-mode_context-mode__ctx_execute_file, Bash(nmap --version), Bash(go run *), and 32 more
 These will apply without asking. Only proceed if you trust this configuration.

 Trusting this folder loads .claude/settings.json and .claude/settings.local.json.
 Security guide

 ❯ No, exit
   Yes, I trust this folder
"""

MCP = """ New MCP server found in .mcp.json: docs

 ❯ 1. Use this and all future MCP servers in this project
   2. Use this MCP server
   3. Continue without using this MCP server

 Enter to confirm · Esc to reject
"""


class DialogTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        os.environ.update({"HOME": cls.tmp.name, "STACK_AGENT_NAME": "claude-7", "BROKER_HOOK_TOKEN": "claude-7.test"})
        spec = importlib.util.spec_from_file_location("relay_dialog", ROOT / "agents" / "inbox-relay.py")
        cls.relay = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(cls.relay)

    @classmethod
    def tearDownClass(cls):
        cls.tmp.cleanup()

    def test_trust_dialog(self):
        d = self.relay.parse_dialog(TRUST)
        self.assertEqual(d["options"], ["No, exit", "Yes, I trust this folder"])
        self.assertEqual(d["selected"], 0)
        self.assertEqual(d["kind"], "trust")
        self.assertTrue(d["text"].startswith("Accessing workspace:"))
        self.assertIn("pre-approves 40 tool permissions", d["text"])
        self.assertNotIn("────", d["text"])

    def test_numbered_options(self):
        d = self.relay.parse_dialog(MCP)
        self.assertEqual(d["options"][1], "Use this MCP server")
        self.assertEqual((len(d["options"]), d["selected"], d["kind"]), (3, 0, "other"))
        self.assertIn("New MCP server found", d["text"])

    def test_no_dialog(self):
        self.assertIsNone(self.relay.parse_dialog(" ❯ \n\n  ? for shortcuts\n"))     # the empty prompt line
        self.assertIsNone(self.relay.parse_dialog("just output\nno marker\n"))
        self.assertIsNone(self.relay.parse_dialog(" ❯ only one option\n"))


if __name__ == "__main__":
    unittest.main()
