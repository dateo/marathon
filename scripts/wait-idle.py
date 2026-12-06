#!/usr/bin/env python3
"""Wait until no team session works, before ./scripts/up.sh recreates the agents.

A restart stops every Claude session: a team session in the middle of a turn
loses that turn and its background shells (the stack resumes the session, not
the turn). So up.sh builds first and then runs this, which asks the broker
(GET /api/activity, /api/phei/teams) every few seconds and returns once no
session of a team is busy or has background shells left.

UP_WAIT: minutes to wait at most (default 30). After that it fails and the
agents keep running; UP_WAIT=0 restarts without waiting. Without a broker
that answers (the first start, or BROKER_TOKEN unset) there is nothing to wait
for.
"""
import json
import os
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path

POLL = 10


def env_values(path):
    values = {}
    try:
        lines = Path(path).read_text().splitlines()
    except OSError:
        return values
    for line in lines:
        if '=' in line and not line.lstrip().startswith('#'):
            key, value = line.split('=', 1)
            values[key.strip()] = value.strip().strip('"').strip("'")
    return values


def team_sessions(teams):
    """Claude session ids of the teams' members (phei names them cc-<id>)."""
    ids = set()
    for view in teams or []:
        for m in (view.get('team') or {}).get('members') or []:
            sid = m.get('sessionId') or ''
            if sid.startswith('cc-'):
                ids.add(sid[3:])
    return ids


def working(activity, members):
    """The team sessions that work: in a turn, or with background shells."""
    out = []
    for agent in (activity or {}).get('agents') or []:
        for s in agent.get('sessions') or []:
            if s.get('sessionId') not in members:
                continue
            if s.get('status') == 'busy' or (s.get('shells') or 0) > 0:
                what = 'in a turn' if s.get('status') == 'busy' else '%d background shell(s)' % s['shells']
                out.append('%s %s (%s): %s' % (agent.get('agent'), s['sessionId'][:8], s.get('title') or 'untitled', what))
    return sorted(out)


def get(base, token, path):
    req = urllib.request.Request(base + path, headers={'Authorization': 'Bearer ' + token})
    with urllib.request.urlopen(req, timeout=10) as r:
        return json.load(r)


def main():
    values = env_values('.env')
    minutes = float(os.environ.get('UP_WAIT') or values.get('UP_WAIT') or 30)
    token = values.get('BROKER_TOKEN', '')
    base = 'http://%s:%s' % (values.get('BROKER_BIND') or '127.0.0.1', values.get('BROKER_PORT') or '8790')
    if minutes <= 0 or not token:
        return 0
    deadline, last = time.time() + minutes * 60, None
    while True:
        try:
            busy = working(get(base, token, '/api/activity'), team_sessions(get(base, token, '/api/phei/teams')))
        except (urllib.error.URLError, OSError, ValueError):
            return 0  # no broker yet: nothing runs that a restart could cut off
        if not busy:
            if last:
                print('Team sessions are idle: restarting.', flush=True)
            return 0
        if busy != last:
            print('Waiting for team sessions before the restart (UP_WAIT=0 restarts at once):\n  ' + '\n  '.join(busy), flush=True)
            last = busy
        if time.time() >= deadline:
            print('Still working after %g minutes; the agents keep running. Run again later, or UP_WAIT=0 ./scripts/up.sh.' % minutes,
                  file=sys.stderr)
            return 1
        time.sleep(POLL)


if __name__ == '__main__':
    sys.exit(main())
