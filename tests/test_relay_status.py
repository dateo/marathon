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


class RelayCase(unittest.TestCase):
    """Loads the relay with a temporary home and writes transcripts there."""

    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        os.environ.update({"HOME": cls.tmp.name, "STACK_AGENT_NAME": "claude-7", "BROKER_HOOK_TOKEN": "claude-7.test"})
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


class RelayStatusTest(RelayCase):
    # ---- status -------------------------------------------------------------------------

    def test_registry_waiting(self):
        st = self.relay.status_of
        self.assertEqual(st({"status": "waiting", "waitingFor": "input needed"}, None, 0), ("waiting", "input needed"))
        self.assertEqual(st({"status": "busy"}, None, 0), ("busy", ""))
        # "shell": the turn ended, background work runs; never judged by the transcript
        self.assertEqual(st({"status": "shell"}, {"last": "tool_result"}, time.time()), ("idle", ""))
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


PNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="


class CurrentStepTest(RelayCase):
    """The step a session runs now comes in words, with its start."""

    def test_tool_has_title_and_start(self):
        line = entry("assistant", timestamp="2026-12-03T10:00:00Z", message={"content": [
            {"type": "tool_use", "id": "t1", "name": "mcp__playwright__browser_click", "input": {"element": "Place order button", "ref": "e7"}}]})
        s = self.relay.scan_transcript(self.transcript(prompt("Check the checkout"), line))
        self.assertEqual(s["tool"]["name"], "mcp__playwright__browser_click")
        self.assertEqual(s["tool"]["title"], "Clicked Place order button")
        self.assertEqual(s["tool"]["at"], "2026-12-03T10:00:00Z")


class MidTurnMessageTest(RelayCase):
    """A message typed while Claude worked, read within the running turn."""

    def test_queued_prompt_shows_as_your_message(self):
        def queued(text, mode="prompt"):
            return entry("attachment", uuid="q-" + mode, timestamp="2026-12-03T10:00:00Z",
                         attachment={"type": "queued_command", "prompt": text, "commandMode": mode, "origin": {"kind": "human"}})
        self.transcript(prompt("Fix the tests"), tool("Bash", {"command": "make test"}),
                        queued("also check the linter"),
                        queued("<task-notification>done</task-notification>", "task-notification"),
                        entry("attachment", attachment={"type": "date", "date": "2026-12-03"}),
                        result("t1", "ok"))
        data, err = self.relay.conversation(SID)
        self.assertIsNone(err)
        mine = [e for e in data["entries"] if e["kind"] == "user"]
        self.assertEqual([e["text"] for e in mine], ["Fix the tests", "also check the linter"])
        self.assertTrue(mine[1]["midTurn"])
        self.assertEqual(mine[1]["ts"], "2026-12-03T10:00:00Z")

    def test_command_that_loaded_a_skill_is_marked(self):
        def command(name):
            return prompt("<command-message>%s</command-message>\n<command-name>/%s</command-name>" % (name, name))
        self.transcript(command("deploy"), entry("user", isMeta=True, message={"content": [{"type": "text", "text": "Base directory for this skill: /s/deploy\n\n# Deploy"}]}),
                        command("mcpskill"), entry("user", isMeta=True, message={"content": 'This skill is served by MCP server "x"'}),
                        command("clear"), entry("user", isMeta=True, message={"content": "<local-command-stdout></local-command-stdout>"}))
        data, err = self.relay.conversation(SID)
        self.assertIsNone(err)
        self.assertEqual([(e["text"], e.get("skill", False)) for e in data["entries"]],
                         [("Command /deploy", True), ("Command /mcpskill", True), ("Command /clear", False)])

    def test_skills_the_session_can_use(self):
        def listing(names, initial):
            return entry("attachment", attachment={"type": "skill_listing", "isInitial": initial, "names": names, "skillCount": len(names)})
        self.transcript(listing(["deploy", "review"], True), prompt("hi"), listing(["tdd"], False),
                        listing(["deploy", "tdd"], True), *[prompt("p%d" % i) for i in range(5)])
        data, err = self.relay.conversation(SID)
        self.assertIsNone(err)
        lists = [e["names"] for e in data["entries"] if e["kind"] == "skills"]
        self.assertEqual(lists, [["deploy", "review"], ["deploy", "review", "tdd"], ["deploy", "tdd"]])
        # The latest list stays when the window of the last entries leaves it out.
        data, _ = self.relay.conversation(SID, limit=3)
        self.assertEqual([e["kind"] for e in data["entries"]], ["skills", "user", "user", "user"])
        self.assertEqual(data["entries"][0]["names"], ["deploy", "tdd"])


class ChatImagesTest(RelayCase):
    """Screenshots in tool results and pasted pictures reach the chat by reference."""

    def test_images_and_page_of_a_browser_step(self):
        shot = {"type": "tool_result", "tool_use_id": "t1", "content": [
            {"type": "text", "text": "### Ran Playwright code\nawait page.screenshot()\n### Page state\n- Page URL: https://example.org/login\n- Page Title: Sign in\n"},
            {"type": "image", "source": {"type": "base64", "media_type": "image/png", "data": PNG}},
            {"type": "image", "source": {"type": "base64", "media_type": "image/svg+xml", "data": "PHN2Zy8+"}},  # not shown: may carry script
        ]}
        lines = [prompt("Look at the login page"),
                 tool("mcp__playwright__browser_take_screenshot", {}),
                 entry("user", message={"content": [shot]}),
                 entry("user", message={"content": [{"type": "text", "text": "this one"},
                                                    {"type": "image", "source": {"type": "base64", "media_type": "image/jpeg", "data": PNG}}]})]
        self.transcript(*lines)
        data, err = self.relay.conversation(SID)
        self.assertIsNone(err)
        res = [e for e in data["entries"] if e["kind"] == "result"][0]
        self.assertEqual(res["page"], {"url": "https://example.org/login", "title": "Sign in"})
        self.assertEqual(len(res["images"]), 1)
        img = res["images"][0]
        off = len(lines[0]) + len(lines[1])
        self.assertEqual(img["ref"], "%d/0/1" % off)
        self.assertEqual(img["type"], "image/png")
        mine = [e for e in data["entries"] if e["kind"] == "user"][-1]
        self.assertEqual(mine["text"], "this one")
        self.assertEqual(mine["images"][0]["ref"], "%d/1" % (off + len(lines[2])))

        got, err = self.relay.chat_image(SID, img["ref"])
        self.assertIsNone(err)
        self.assertEqual(got, {"type": "image/png", "data": PNG})
        got, err = self.relay.chat_image(SID, mine["images"][0]["ref"])
        self.assertEqual(got["type"], "image/jpeg")

        # References into the middle of a line, to text, out of range, malformed.
        for ref in ["%d/0/1" % (off + 1), "%d/0/0" % off, "%d/0/2" % off, "%d/0/9" % off, "999999/0", "../0", "1/2/3/4", ""]:
            got, err = self.relay.chat_image(SID, ref)
            self.assertIsNone(got, ref)
            self.assertTrue(err, ref)
        self.assertEqual(self.relay.chat_image("not-a-session", "0/0")[1], "invalid session id")

    def test_offsets_hold_from_a_cursor(self):
        first = prompt("hello")
        shot = entry("user", message={"content": [{"type": "tool_result", "tool_use_id": "t1", "content": [
            {"type": "image", "source": {"type": "base64", "media_type": "image/png", "data": PNG}}]}]})
        self.transcript(first, tool("mcp__qemu__vm_screenshot", {"name": "vm"}), shot)
        _, err = self.relay.conversation(SID)
        cursor = len(first)
        data, err = self.relay.conversation(SID, cursor)
        ref = [e for e in data["entries"] if e["kind"] == "result"][0]["images"][0]["ref"]
        got, err = self.relay.chat_image(SID, ref)
        self.assertEqual((got or {}).get("data"), PNG, err)


class StepWordsTest(RelayCase):
    def test_browser_and_vm_steps_in_words(self):
        t = self.relay.step_title
        self.assertEqual(t("mcp__playwright__browser_navigate", {"url": "http://claude-2:5173/login"}), "Opened http://claude-2:5173/login")
        self.assertEqual(t("mcp__playwright__browser_take_screenshot", {}), "Took a screenshot")
        self.assertEqual(t("mcp__playwright__browser_click", {"element": "Sign in button", "ref": "e3"}), "Clicked Sign in button")
        self.assertEqual(t("mcp__chrome-devtools__click", {"uid": "1_3"}), "Clicked an element")
        self.assertEqual(t("mcp__chrome-devtools-local__navigate_page", {"url": "https://example.org"}), "Opened https://example.org")
        self.assertEqual(t("mcp__qemu__vm_screenshot", {"name": "fw6d"}), "Took a screenshot of the VM fw6d")
        self.assertEqual(t("mcp__playwright__browser_install", {}), "Used browser install (playwright)")
        self.assertEqual(t("mcp__gitlab__get_issue", {}), "Used get issue (gitlab)")
