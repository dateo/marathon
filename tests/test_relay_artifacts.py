"""The relay's part of the artifact library (agents/inbox-relay.py, artifact_*):
it finds the claude-artifacts tool calls in the transcripts, pairs each with its
answer, reads publish_files' files from disk and reports them to the broker."""
import base64
import importlib.util
import json
import os
import pathlib
import tempfile
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[1]
SID = "5b8f2a52-1111-2222-3333-444455556666"


def line(kind, content, ts="2026-12-04T10:00:00Z"):
    return json.dumps({"type": kind, "timestamp": ts, "message": {"role": kind, "content": content}}) + "\n"


def use(tid, name, inp):
    return line("assistant", [{"type": "tool_use", "id": tid, "name": name, "input": inp}])


def answer(tid, text, error=False, ts="2026-12-04T10:00:05Z"):
    return line("user", [{"type": "tool_result", "tool_use_id": tid, "is_error": error,
                          "content": [{"type": "text", "text": text}]}], ts)


class RelayArtifactsTest(unittest.TestCase):

    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        os.environ.update({"HOME": cls.tmp.name, "STACK_AGENT_NAME": "claude-7", "BROKER_HOOK_TOKEN": "claude-7.test"})
        spec = importlib.util.spec_from_file_location("relay_artifacts", ROOT / "agents" / "inbox-relay.py")
        cls.relay = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(cls.relay)

    @classmethod
    def tearDownClass(cls):
        cls.tmp.cleanup()

    def transcript(self, *lines):
        d = pathlib.Path(self.relay.CLAUDE_DIR) / "projects" / "-src-x"
        d.mkdir(parents=True, exist_ok=True)
        p = d / (SID + ".jsonl")
        p.write_text("".join(lines))
        return str(p)

    def test_pairs_calls_with_answers_and_waits_for_a_missing_one(self):
        site = pathlib.Path(self.tmp.name) / "site.css"
        site.write_text("p{}")
        lines = [
            use("t1", "mcp__claude-artifacts__publish_version", {"title": "Q3", "content": "<p>Q3</p>"}),
            answer("t1", '{"slug":"902a3ca1-01da-492d-8583-7cf063d64504","version":"v1"}'),
            use("t0", "Bash", {"command": "ls"}),  # not an artifact call
            answer("t0", "a\nb"),
            use("t2", "mcp__claude-artifacts__publish_files", {"files": [
                {"as": "site.css", "path": str(site)}, {"as": "gone.png", "path": "/nowhere/gone.png"}, {"as": "rel", "path": "rel.txt"}]}),
            answer("t2", '{"slug":"902a3ca1-01da-492d-8583-7cf063d64504","version":"v2"}'),
            use("t3", "mcp__claude-artifacts__edit_version", {"slug": "x", "edits": []}),
            answer("t3", "conflict", error=True),
        ]
        waiting = use("t4", "mcp__claude-artifacts__read_artifact", {"slug": "902a3ca1-01da-492d-8583-7cf063d64504"})
        path = self.transcript(*lines, waiting)
        events, resume = self.relay.artifact_scan(path, 0)
        self.assertEqual([(e["id"], e["tool"], e["error"]) for e in events],
                         [("t1", "publish_version", False), ("t2", "publish_files", False), ("t3", "edit_version", True)])
        self.assertEqual(events[0]["session"], SID)
        self.assertEqual(events[0]["input"]["content"], "<p>Q3</p>")
        self.assertEqual(events[0]["ts"], "2026-12-04T10:00:05Z")
        files = events[1]["files"]
        self.assertEqual(files[0], {"as": "site.css", "data": base64.b64encode(b"p{}").decode()})
        self.assertEqual([f["as"] for f in files[1:]], ["gone.png", "rel"])
        self.assertTrue(all("error" in f and "data" not in f for f in files[1:]))
        # The read without an answer keeps the offset at its line.
        self.assertEqual(resume, len("".join(lines).encode()))

        # Its answer arrives: the next round from that offset reports it.
        with open(path, "a") as fh:
            fh.write(answer("t4", '{"slug":"902a3ca1-01da-492d-8583-7cf063d64504"}<untrusted-document-1>x</untrusted-document-1>'))
            fh.write('{"type":"user","message"')  # half a line: not read yet
        events, resume2 = self.relay.artifact_scan(path, resume)
        self.assertEqual([e["id"] for e in events], ["t4"])
        self.assertIn("untrusted-document-1", events[0]["result"])
        self.assertEqual(resume2, os.path.getsize(path) - len('{"type":"user","message"'))

    def test_a_round_reports_to_the_broker_and_moves_on(self):
        path = self.transcript(use("t1", "mcp__claude-artifacts__list_artifacts", {}),
                               answer("t1", '{"artifacts":[]}'))
        sent = []
        self.relay.call = lambda method, p, body=None, timeout=40: sent.append((method, p, body)) or (204, None)
        self.relay._identity.update({"at": 9e18, "data": {"email": "alice@example.org"}})
        offsets = self.relay.artifact_round({})
        self.assertEqual(offsets[path], os.path.getsize(path))
        self.assertEqual(len(sent), 1)
        method, p, body = sent[0]
        self.assertEqual((method, p, body["agent"], body["account"]), ("POST", "/relay/artifacts", "claude-7", "alice@example.org"))
        self.assertEqual([e["tool"] for e in body["events"]], ["list_artifacts"])
        # Nothing new: no report.
        sent.clear()
        self.relay.artifact_round(offsets)
        self.assertEqual(sent, [])

    def test_the_relay_announces_artifacts(self):
        src = (ROOT / "agents" / "inbox-relay.py").read_text()
        self.assertIn('"start-options", "artifacts", "uploads"]', src)
        self.assertIn("threading.Thread(target=artifact_loop, daemon=True).start()", src)


if __name__ == "__main__":
    unittest.main()
