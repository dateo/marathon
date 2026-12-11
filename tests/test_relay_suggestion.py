"""The relay reads Claude Code's suggested next prompt: the dimmed text in the
input box after a turn (tmux capture-pane -e, so the escape codes are kept)."""
import importlib.util
import os
import pathlib
import tempfile
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[1]

RULE = "\x1b[38;5;244m" + "─" * 120
FOOTER = "\x1b[39m  \x1b[38;5;220m⏵⏵ auto mode on\x1b[38;5;246m · \x1b[38;5;44m1 shell\x1b[39m"
# As claude-2 showed it: ❯, a no-break space, then the suggestion dimmed (ESC[2m).
SUGGESTED = "\n".join([
    "\x1b[38;5;246m✻\x1b[39m \x1b[38;5;246mChurned for 38s · done 9:41 PM\x1b[39m",
    RULE,
    "\x1b[39m❯ \x1b[2malso restart the other codex deployments",
    "\x1b[0m" + RULE,
    FOOTER,
])
SHORT = "\n".join([RULE, "\x1b[39m❯ \x1b[2mcontinue\x1b[0m\x1b[39m\x1b[49m", RULE, FOOTER])
# A long suggestion wraps inside the box.
WRAPPED = "\n".join([RULE, "\x1b[39m❯ \x1b[2mrun the acceptance tests again on op-test and",
                     "  then merge !20\x1b[0m", RULE, FOOTER])
# What the user typed and has not sent is not dimmed.
TYPED = "\n".join([RULE, "\x1b[39m❯ fix the flaky test", RULE, FOOTER])
EMPTY = "\n".join([RULE, "\x1b[39m❯ ", RULE, FOOTER])
# An earlier prompt in the conversation, with no input box around it.
HISTORY = "\n".join(["", "\x1b[38;5;246m\x1b[48;5;237m❯ \x1b[2mAnswers to the open points:\x1b[39m", "", "", ""])
DIALOG = " New MCP server found in .mcp.json: docs\n\n ❯ 1. Use this and all future MCP servers in this project\n   2. Use this MCP server\n"


class SuggestionTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        os.environ.update({"HOME": cls.tmp.name, "STACK_AGENT_NAME": "claude-7", "BROKER_HOOK_TOKEN": "claude-7.test"})
        spec = importlib.util.spec_from_file_location("relay_suggestion", ROOT / "agents" / "inbox-relay.py")
        cls.relay = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(cls.relay)

    @classmethod
    def tearDownClass(cls):
        cls.tmp.cleanup()

    def test_the_dimmed_text_in_the_input_box_is_the_suggestion(self):
        self.assertEqual(self.relay.input_suggestion(SUGGESTED), "also restart the other codex deployments")
        self.assertEqual(self.relay.input_suggestion(SHORT), "continue")

    def test_a_wrapped_suggestion_is_one_line(self):
        self.assertEqual(self.relay.input_suggestion(WRAPPED), "run the acceptance tests again on op-test and then merge !20")

    def test_typed_text_an_empty_box_and_other_screens_are_no_suggestion(self):
        for screen in (TYPED, EMPTY, HISTORY, DIALOG, ""):
            self.assertEqual(self.relay.input_suggestion(screen), "", screen)


if __name__ == "__main__":
    unittest.main()
