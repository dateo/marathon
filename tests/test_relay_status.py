"""The relay's session status, current step and rename (stack-inbox-relay)."""
import importlib.util
import json
import os
import pathlib
import tempfile
import time
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[1]
SID = "0b9c1f6e-1111-4222-8333-444455556666"


def entry(kind, **kw):
    return json.dumps({"type": kind, **kw}, separators=(",", ":")) + "\n"  # compact, as Claude Code writes


def tool(name, inp, tid="t1"):
    return entry("assistant", message={"content": [{"type": "tool_use", "id": tid, "name": name, "input": inp}]})


def result(tid, text, error=False):
    block = {"type": "tool_result", "tool_use_id": tid, "content": text}
    if error:
        block["is_error"] = True
    return entry("user", message={"content": [block]})


def prompt(text):
    return entry("user", message={"content": text})


class RelayStatusTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        os.environ.update({"HOME": cls.tmp.name, "STACK_AGENT_NAME": "claude-7", "MCP_GATEWAY_KEY": "test"})
        spec = importlib.util.spec_from_file_location("relay_status", ROOT / "agents" / "inbox-relay.py")
        cls.relay = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(cls.relay)

    @classmethod
    def tearDownClass(cls):
        cls.tmp.cleanup()

    def transcript(self, *lines, sid=SID):
        d = pathlib.Path(self.relay.CLAUDE_DIR) / "projects" / "-src-x"
        d.mkdir(parents=True, exist_ok=True)
        p = d / (sid + ".jsonl")
        p.write_text("".join(lines))
        self.relay._scan.pop(str(p), None)
        return str(p)

    # ---- status -------------------------------------------------------------------------

    def test_registry_waiting(self):
        st = self.relay.status_of
        self.assertEqual(st({"status": "waiting", "waitingFor": "input needed"}, None, 0), ("waiting", "input needed"))
        self.assertEqual(st({"status": "busy"}, None, 0), ("busy", ""))
        self.assertEqual(st({}, {"last": "user"}, time.time()), ("busy", ""))
        self.assertEqual(st({}, {"last": "assistant_text"}, time.time()), ("idle", ""))

    # ---- step ---------------------------------------------------------------------------

    def test_step_todowrite(self):
        p = self.transcript(tool("TodoWrite", {"todos": [
            {"content": "Write tests", "status": "completed", "activeForm": "Writing tests"},
            {"content": "Run tests", "status": "in_progress", "activeForm": "Running tests"}]}))
        self.assertEqual(self.relay.scan_transcript(p)["step"], "Running tests")

    def test_step_task_tools(self):
        p = self.transcript(
            tool("TaskCreate", {"subject": "Read the code", "activeForm": "Reading the code"}, "a"),
            result("a", "Task #1 created successfully: Read the code"),
            tool("TaskCreate", {"subject": "Fix the bug", "activeForm": "Fixing the bug"}, "b"),
            result("b", "Task #2 created successfully: Fix the bug"),
            tool("TaskUpdate", {"taskId": "2", "status": "in_progress"}, "c"))
        self.assertEqual(self.relay.scan_transcript(p)["step"], "Fixing the bug")
        with open(p, "a") as f:
            f.write(tool("TaskUpdate", {"taskId": "2", "status": "completed"}, "d"))
        self.assertEqual(self.relay.scan_transcript(p)["step"], "")

    def test_step_progress(self):
        p = self.transcript(tool("mcp__phei__notify_progress",
                                 {"run_id": "r_1", "message": "Deploying codex for !1587: opened flux !1023. More."}))
        self.assertEqual(self.relay.scan_transcript(p)["step"], "Deploying codex for !1587: opened flux !1023.")

    def test_step_cleared_by_notify_end(self):
        p = self.transcript(tool("mcp__phei__notify_progress", {"run_id": "r_1", "message": "Deploying codex."}, "a"),
                            tool("mcp__phei__notify_end", {"run_id": "r_1", "status": "done"}, "b"))
        self.assertEqual(self.relay.scan_transcript(p)["step"], "")

    def test_step_task_ids_come_from_the_result(self):
        """Claude Code numbers tasks itself (a shared list, failed creates): the id is
        the one its result names, not a count."""
        p = self.transcript(
            tool("TaskCreate", {"subject": "Broken", "activeForm": "Breaking"}, "a"),
            result("a", "Error: something failed", error=True),
            tool("TaskCreate", {"subject": "Fix the bug", "activeForm": "Fixing the bug"}, "b"),
            result("b", "Task #7 created successfully: Fix the bug"),
            tool("TaskUpdate", {"taskId": "7", "status": "in_progress"}, "c"))
        self.assertEqual(self.relay.scan_transcript(p)["step"], "Fixing the bug")

    def test_step_cleared_by_prompt(self):
        p = self.transcript(tool("TodoWrite", {"todos": [{"content": "Run tests", "status": "in_progress"}]}),
                            prompt("now something else"))
        self.assertEqual(self.relay.scan_transcript(p)["step"], "")

    # ---- rename -------------------------------------------------------------------------

    def test_rename_appends_record(self):
        p = self.transcript(entry("ai-title", aiTitle="Claude's title", sessionId=SID))
        self.assertIsNone(self.relay.rename_session(SID, "  Fix login  "))
        last = json.loads(pathlib.Path(p).read_text().splitlines()[-1])
        self.assertEqual(last, {"type": "custom-title", "customTitle": "Fix login", "sessionId": SID})
        self.assertEqual(self.relay.scan_transcript(p)["title"], "Fix login")

    def test_rename_empty_reverts(self):
        p = self.transcript(entry("ai-title", aiTitle="Claude's title", sessionId=SID),
                            entry("custom-title", customTitle="Old name", sessionId=SID))
        self.assertEqual(self.relay.scan_transcript(p)["title"], "Old name")
        self.assertIsNone(self.relay.rename_session(SID, ""))
        self.assertEqual(self.relay.scan_transcript(p)["title"], "Claude's title")

    def test_rename_missing_transcript(self):
        self.assertEqual(self.relay.rename_session("0b9c1f6e-1111-4222-8333-000000000000", "x"), "no transcript for this session")


if __name__ == "__main__":
    unittest.main()
