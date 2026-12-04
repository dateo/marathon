"""megalinter/server.py: which callers it accepts and which folder it scans."""
import importlib.util
import json
import os
import re
import tempfile
import threading
import unittest
import urllib.error
import urllib.request
from http.server import ThreadingHTTPServer
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parents[1]
KEY = 'k' * 24  # a fake gateway key; repeated letters, so not secret-shaped


def load(workspace):
    env = {'MEGALINTER_API_KEY': KEY, 'MEGALINTER_WORKSPACE': str(workspace)}
    with mock.patch.dict(os.environ, env):
        spec = importlib.util.spec_from_file_location('megalinter_server', ROOT / 'megalinter' / 'server.py')
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
    return mod


class MegaLinterServerTest(unittest.TestCase):

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        # A folder that does not exist: the server answers before it starts MegaLinter.
        self.server = load(Path(self.tmp.name) / 'missing')
        self.httpd = ThreadingHTTPServer(('127.0.0.1', 0), self.server.Handler)
        threading.Thread(target=self.httpd.serve_forever, daemon=True).start()
        self.addCleanup(self.httpd.server_close)
        self.addCleanup(self.httpd.shutdown)

    def run_as(self, agent, key=KEY):
        req = urllib.request.Request(
            'http://127.0.0.1:%d/run' % self.httpd.server_port,
            data=json.dumps({'agent': agent}).encode(),
            headers={'Authorization': 'Bearer ' + key, 'Content-Type': 'application/json'})
        try:
            with urllib.request.urlopen(req) as resp:
                return resp.status, json.load(resp)
        except urllib.error.HTTPError as e:
            return e.code, json.load(e)

    def test_scans_the_configured_workspace(self):
        self.assertEqual(self.server.WORKSPACE, Path(self.tmp.name) / 'missing')

    def test_every_agent_is_accepted(self):
        for agent in ('agent-1', 'agent-5', 'agent-6', 'agent-64', 'agent-local-1'):
            with self.subTest(agent=agent):
                self.assertEqual(self.run_as(agent), (500, {'error': 'workspace not mounted'}))

    def test_other_names_are_refused(self):
        for agent in ('agent-0', 'agent-', 'claude-1', 'agent-1/../x', 'agent-1\n', 'agent-1000'):
            with self.subTest(agent=agent):
                self.assertEqual(self.run_as(agent), (400, {'error': 'invalid agent'}))

    def test_a_wrong_key_is_refused(self):
        self.assertEqual(self.run_as('agent-1', key='w' * 24)[0], 401)


class MegaLinterComposeTest(unittest.TestCase):

    def test_it_scans_where_the_repositories_are_mounted(self):
        text = (ROOT / 'compose.yaml').read_text()
        service = re.search(r'(?ms)^  megalinter:\n(.*?)(?=^  \S|\Z)', text).group(1)
        workspace = re.search(r'MEGALINTER_WORKSPACE: (\S+)', service).group(1)
        target = re.search(r'target: (\S+)', service).group(1)
        self.assertEqual(workspace, target)


if __name__ == '__main__':
    unittest.main()
