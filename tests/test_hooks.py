"""The commit-msg hook: attribution is rejected, naming the product is not."""
import pathlib
import subprocess
import tempfile
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[1]
HOOK = ROOT / "scripts" / "hooks" / "commit-msg"
# Built from parts: the pre-commit hook rejects added lines that spell these out.
TRAILER = "Co-" + "Authored-By"
NOTE = "Generated" + " with"
ADDRESS = "noreply" + "@anthropic.com"


def check(message):
    with tempfile.NamedTemporaryFile("w", suffix=".msg") as f:
        f.write(message)
        f.flush()
        return subprocess.run(["sh", str(HOOK), f.name], capture_output=True).returncode


class CommitMsgTest(unittest.TestCase):
    def test_product_name_is_allowed(self):
        self.assertEqual(check("feat: log an agent in to Claude Code from the web UI\n\n"
                               "claude-local-1 runs on vLLM (CLAUDE_CODE_ENABLE_TODO_TOOLS).\n"), 0)

    def test_attribution_is_rejected(self):
        for line in (TRAILER + ": Someone <" + ADDRESS + ">",
                     TRAILER.lower() + ": a person <a@example.com>",
                     NOTE + " some tool",
                     "Reply to " + ADDRESS):
            with self.subTest(line=line):
                self.assertEqual(check("fix: something\n\n" + line + "\n"), 1)

    def test_comment_lines_are_ignored(self):
        self.assertEqual(check("fix: something\n# " + TRAILER + ": in a git comment\n"), 0)


if __name__ == "__main__":
    unittest.main()
