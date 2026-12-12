"""tui/sessions.py delete: a running session whose turn has finished is ended
first with --end; a busy one is refused; without --end a running one is kept."""
import hashlib
import json
import os
import pathlib
import subprocess
import sys
import tempfile
import time
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "tui" / "sessions.py"
SID = "0b9c1f6e-1111-4222-8333-444455556666"


def proc_start(pid):
    try:
        stat = pathlib.Path("/proc/%d/stat" % pid).read_text()
    except OSError:
        return None
    return stat[stat.rindex(")") + 2:].split()[19]


def alive(pid, started):
    return proc_start(pid) == started


class DeleteTest(unittest.TestCase):
    def setUp(self):
        self.home = tempfile.TemporaryDirectory()
        self.addCleanup(self.home.cleanup)
        self.base = pathlib.Path(self.home.name) / ".claude"
        project = self.base / "projects" / "-work"
        project.mkdir(parents=True)
        (project / (SID + ".jsonl")).write_text("{}\n")
        (self.base / "sessions").mkdir()
        # Not our child (the shell exits), so it is reaped as soon as it ends.
        out = subprocess.run(["sh", "-c", "sleep 60 >/dev/null 2>&1 & echo $!"], capture_output=True, text=True)
        self.pid = int(out.stdout.strip())
        self.started = proc_start(self.pid)
        self.addCleanup(self.kill)

    def kill(self):
        if alive(self.pid, self.started):
            os.kill(self.pid, 9)

    def register(self, status):
        (self.base / "sessions" / ("%d.json" % self.pid)).write_text(json.dumps(
            {"pid": self.pid, "sessionId": SID, "status": status, "procStart": self.started}))

    def delete(self, *flags):
        env = dict(os.environ, HOME=self.home.name, CLAUDE_CODE_TMPDIR=str(pathlib.Path(self.home.name) / "tmp"))
        out = subprocess.run([sys.executable, "-I", "-c", SCRIPT.read_text(), "delete", SID, *flags],
                             capture_output=True, text=True, env=env, timeout=30)
        return json.loads(out.stdout)

    def transcript(self):
        return (self.base / "projects" / "-work" / (SID + ".jsonl")).exists()

    def test_running_session_is_kept_without_end(self):
        self.register("idle")
        res = self.delete()
        self.assertFalse(res["ok"])
        self.assertIn("running", res["error"])
        self.assertTrue(alive(self.pid, self.started))
        self.assertTrue(self.transcript())

    def test_finished_turn_is_ended_and_deleted(self):
        self.register("idle")
        res = self.delete("--end")
        self.assertTrue(res["ok"], res)
        for _ in range(50):
            if not alive(self.pid, self.started):
                break
            time.sleep(0.05)
        self.assertFalse(alive(self.pid, self.started))
        self.assertFalse(self.transcript())

    def test_busy_session_is_refused(self):
        self.register("busy")
        res = self.delete("--end")
        self.assertFalse(res["ok"])
        self.assertIn("working", res["error"])
        self.assertTrue(alive(self.pid, self.started))
        self.assertTrue(self.transcript())


    def temp(self, sid):
        root = pathlib.Path(self.home.name) / "tmp" / ("claude-%d" % os.getuid())
        pad = root / "s" / str(int.from_bytes(hashlib.sha256(sid.encode()).digest()[:8], "big") % 10**12) / "scratchpad"
        out = root / "-work" / sid / "tasks"
        for d in (pad, out):
            d.mkdir(parents=True)
        return pad, out

    def test_delete_removes_the_temporary_folders(self):
        pad, out = self.temp(SID)
        other, _ = self.temp("0b9c1f6e-9999-4222-8333-444455556666")
        res = self.delete()
        self.assertTrue(res["ok"], res)
        self.assertFalse(pad.parent.exists())
        self.assertFalse(out.parent.exists())
        self.assertTrue(other.exists())

    def test_delete_removes_read_only_trees(self):
        pad, _ = self.temp(SID)
        ro = pad / "gomod" / "mod@v1"
        ro.mkdir(parents=True)
        (ro / "a.go").write_text("package a")
        os.chmod(ro, 0o555)
        os.chmod(ro.parent, 0o555)
        res = self.delete()
        self.assertTrue(res["ok"], res)
        self.assertFalse(pad.parent.exists())

    def test_delete_keeps_a_scratchpad_with_unsaved_work(self):
        pad, out = self.temp(SID)
        subprocess.run(["git", "init", "-q", str(pad / "clone")], check=True)
        (pad / "clone" / "new.txt").write_text("work")
        res = self.delete()
        self.assertTrue(res["ok"], res)
        self.assertTrue((pad / "clone" / "new.txt").exists())
        self.assertFalse(out.parent.exists())
        self.assertIn("unsaved git work", res["kept"][0])
        self.assertFalse(self.transcript())

if __name__ == "__main__":
    unittest.main()
