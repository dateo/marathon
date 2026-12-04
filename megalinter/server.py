#!/usr/bin/env python3
"""Minimal fixed-target MegaLinter API using only Python stdlib.

Every agent (agent-N, agent-local-N) scans the same bind-mounted host
directory, MEGALINTER_WORKSPACE: the shared repositories at the path the agents
see them. No caller-supplied shell commands, CLI arguments or paths.
"""
import hmac
import json
import os
import re
import signal
import subprocess
import threading
import time
import tempfile
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

# compose.yaml sets it to REPOS_TARGET, where SHARED_REPOS_DIR is mounted.
WORKSPACE = Path(os.environ.get("MEGALINTER_WORKSPACE", "/workspace"))
# AGENT_ID of an agent (scripts/agents-config.py): it only names the caller.
AGENT_ID = re.compile(r"agent-(local-)?[1-9][0-9]{0,2}")
SCAN_LOCK = threading.Lock()
API_KEY = os.environ.get("MEGALINTER_API_KEY", "")
TIMEOUT = max(30, min(int(os.environ.get("MEGALINTER_TIMEOUT", "1200")), 3600))
MAX_RESULT_CHARS = 120_000


class Handler(BaseHTTPRequestHandler):
    def _response(self, code, data):
        encoded = json.dumps(data).encode("utf8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(encoded)))
        self.end_headers()
        self.wfile.write(encoded)

    def _allowed(self):
        # Refuse startup with an unset key rather than silently exposing a server.
        expected = f"Bearer {API_KEY}"
        got = self.headers.get("Authorization", "")
        return hmac.compare_digest(got, expected)

    def do_GET(self):
        if self.path == "/health":
            return self._response(200, {"status": "ok"})
        return self._response(404, {"error": "not found"})

    def do_POST(self):
        if not self._allowed():
            return self._response(401, {"error": "unauthorized"})
        if self.path != "/run":
            return self._response(404, {"error": "not found"})
        try:
            length = int(self.headers.get("Content-Length", "0"))
            if length < 1 or length > 1024:
                return self._response(413, {"error": "bad request length"})
            request = json.loads(self.rfile.read(length))
            if not isinstance(request, dict) or set(request) != {"agent"}:
                return self._response(400, {"error": "only agent is permitted"})
            agent = request["agent"]
            if not isinstance(agent, str) or not AGENT_ID.fullmatch(agent):
                return self._response(400, {"error": "invalid agent"})
        except (ValueError, TypeError, UnicodeDecodeError, json.JSONDecodeError):
            return self._response(400, {"error": "invalid JSON body"})

        if not SCAN_LOCK.acquire(blocking=False):
            return self._response(409, {"error": "another MegaLinter run is in progress"})
        try:
            workspace = WORKSPACE
            if not workspace.is_dir():
                return self._response(500, {"error": "workspace not mounted"})
            env = os.environ.copy()
            env.update({
                "DEFAULT_WORKSPACE": str(workspace),
                "VALIDATE_ALL_CODEBASE": "true",
                "APPLY_FIXES": "none",
                "REPORT_OUTPUT_FOLDER": "megalinter-reports",
                "DISABLE_ERRORS": "false",
            })
            started = time.monotonic()
            with tempfile.TemporaryFile(mode="w+b") as output_file:
                process = subprocess.Popen(
                    ["python", "-m", "megalinter.run"],
                    stdout=output_file,
                    stderr=subprocess.STDOUT,
                    env=env,
                    cwd="/",
                    start_new_session=True,
                )
                try:
                    code = process.wait(timeout=TIMEOUT)
                    timed_out = False
                except subprocess.TimeoutExpired:
                    os.killpg(process.pid, signal.SIGKILL)
                    process.wait()
                    code = 124
                    timed_out = True
                output_file.seek(0, os.SEEK_END)
                end_offset = output_file.tell()
                output_file.seek(max(0, end_offset - MAX_RESULT_CHARS * 4))
                output = output_file.read().decode("utf8", errors="replace")[-MAX_RESULT_CHARS:]
            self._response(200, {
                "agent": agent,
                "exit_code": code,
                "timed_out": timed_out,
                "duration_seconds": round(time.monotonic() - started, 1),
                "output": output[-MAX_RESULT_CHARS:],
                "reports": str(workspace / "megalinter-reports"),
            })
        except Exception as exc:
            self._response(500, {"error": f"MegaLinter runner error: {type(exc).__name__}"})
        finally:
            SCAN_LOCK.release()

    def log_message(self, format, *args):
        print("[megalinter-http] " + format % args, flush=True)


if __name__ == "__main__":
    if not API_KEY or len(API_KEY) < 16:
        raise SystemExit("MEGALINTER_API_KEY must contain at least 16 characters")
    httpd = ThreadingHTTPServer(("0.0.0.0", 8079), Handler)
    print("MegaLinter fixed-target API listening at :8079", flush=True)
    httpd.serve_forever()
