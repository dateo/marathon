"""The relay's part of files in chat messages (agents/inbox-relay.py,
save_upload): it saves each under ~/chat-uploads/<session>/ with a safe name,
never over an earlier file, and answers the path."""
import base64
import importlib.util
import os
import pathlib
import stat
import tempfile
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[1]
SID = "5b8f2a52-1111-2222-3333-444455556666"


class RelayUploadsTest(unittest.TestCase):

    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        os.environ.update({"HOME": cls.tmp.name, "STACK_AGENT_NAME": "claude-7", "BROKER_HOOK_TOKEN": "claude-7.test"})
        spec = importlib.util.spec_from_file_location("relay_uploads", ROOT / "agents" / "inbox-relay.py")
        cls.relay = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(cls.relay)

    @classmethod
    def tearDownClass(cls):
        cls.tmp.cleanup()

    def test_names_are_made_safe(self):
        n = self.relay.upload_name
        self.assertEqual(n("IMG 0042.HEIC"), "IMG_0042.HEIC")
        self.assertEqual(n("../../.bashrc"), "bashrc")
        self.assertEqual(n("C:\\Users\\me\\report $(id).pdf"), "report_id_.pdf")
        self.assertEqual(n("Prüfbericht.pdf"), "Prüfbericht.pdf")
        self.assertEqual(n(""), "file")
        self.assertEqual(n("..."), "file")
        self.assertEqual(len(n("a" * 300 + ".png")), 84)

    def test_saves_each_file_once_and_answers_its_path(self):
        data = base64.b64encode(b"\x89PNG photo").decode()
        first, err = self.relay.save_upload(SID, "photo.png", data)
        self.assertIsNone(err)
        folder = os.path.join(self.tmp.name, "chat-uploads", SID)
        self.assertEqual(first, {"path": os.path.join(folder, "photo.png"), "bytes": 10})
        with open(first["path"], "rb") as fh:
            self.assertEqual(fh.read(), b"\x89PNG photo")
        self.assertEqual(stat.S_IMODE(os.stat(first["path"]).st_mode), 0o600)
        self.assertEqual(stat.S_IMODE(os.stat(folder).st_mode), 0o700)
        second, _ = self.relay.save_upload(SID, "photo.png", data)
        self.assertEqual(second["path"], os.path.join(folder, "photo-1.png"))

    def test_refuses_what_it_cannot_save(self):
        s = self.relay.save_upload
        self.assertEqual(s("../etc", "a.txt", "YQ==")[1], "invalid session id")
        self.assertEqual(s(SID, "a.txt", "not base64!")[1], "the file is not base64")
        self.assertEqual(s(SID, "a.txt", "")[1], "the file is empty")
        big = base64.b64encode(b"x" * (self.relay.UPLOAD_MAX + 1)).decode()
        self.assertEqual(s(SID, "a.txt", big)[1], "the file is larger than 20 MB")

    def test_the_relay_announces_uploads_and_claude_may_read_them(self):
        src = (ROOT / "agents" / "inbox-relay.py").read_text()
        self.assertIn('"artifacts", "uploads"]', src)
        self.assertIn('elif d.get("kind") == "upload":', src)
        settings = (ROOT / "agents" / "managed-settings.json").read_text()
        self.assertIn('"Read(~/chat-uploads/**)"', settings)


if __name__ == "__main__":
    unittest.main()
