#!/usr/bin/env python3
"""The agents' restart in ./scripts/up.sh: wait for the team, then resume.

A restart stops every Claude session: a team session in the middle of a turn
loses that turn and its background shells, and the relays only report the
stopped sessions (the web UI offers Resume). up.sh builds first, then:

    agent-restart.py wait          until no team session is in a turn or has
                                   background shells (GET /api/activity,
                                   /api/phei/teams), at most UP_WAIT minutes
                                   (default 30; 0 does not wait). Fails after
                                   that, and the agents keep running.
    agent-restart.py save FILE     the sessions running now, into FILE
    (docker compose up)
    agent-restart.py resume FILE   resumes those of them the restart stopped,
                                   once each relay reports it
                                   (POST /api/restarted/resume); UP_RESUME=0
                                   leaves them to the web UI's Resume.

Without a broker that answers (the first start, or BROKER_TOKEN unset) there
is nothing to wait for or resume.
"""
import datetime
import json
import os
import re
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path

POLL = 10
RESUME_WAIT = 180  # seconds for the relays to report the stopped sessions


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


def setting(values, key, default):
    return os.environ.get(key) or values.get(key) or default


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


def reported_at(agent):
    """When the agent's relay last reported (epoch seconds), 0 if unknown."""
    m = re.match(r'(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(\.\d+)?(Z|[+-]\d\d:\d\d)$', agent.get('updated') or '')
    if not m:
        return 0
    frac = (m.group(2) or '.0')[:7]
    return datetime.datetime.fromisoformat(m.group(1) + frac + m.group(3).replace('Z', '+00:00')).timestamp()


def fresh(activity, since):
    """The agents whose relay reported after since: a report from before the
    restart still lists the sessions as running."""
    return [a for a in (activity or {}).get('agents') or [] if reported_at(a) >= since]


def running(activity, since=0):
    """[(agent, session id)] of the sessions running now."""
    return sorted((a.get('agent'), s['sessionId']) for a in fresh(activity, since)
                  for s in a.get('sessions') or [] if s.get('sessionId'))


def stopped(activity, since=0):
    """{(agent, session id)} the relays report as stopped by a restart."""
    return {(a.get('agent'), r.get('sessionId')) for a in fresh(activity, since)
            for r in a.get('restarted') or [] if r.get('sessionId')}


class Broker:
    def __init__(self, values):
        self.token = values.get('BROKER_TOKEN', '')
        self.base = 'http://%s:%s' % (values.get('BROKER_BIND') or '127.0.0.1', values.get('BROKER_PORT') or '8790')

    def call(self, path, body=None):
        req = urllib.request.Request(self.base + path, headers={'Authorization': 'Bearer ' + self.token})
        if body is not None:
            req.data = json.dumps(body).encode()
            req.add_header('Content-Type', 'application/json')
            req.add_header('Origin', self.base)  # the web UI's API takes changes from its own origin only
        with urllib.request.urlopen(req, timeout=15) as r:
            return json.load(r)


def wait(broker, minutes):
    if minutes <= 0:
        return 0
    deadline, last = time.time() + minutes * 60, None
    while True:
        try:
            busy = working(broker.call('/api/activity'), team_sessions(broker.call('/api/phei/teams')))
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


def save(broker, path):
    try:
        sessions = running(broker.call('/api/activity'))
    except (urllib.error.URLError, OSError, ValueError):
        sessions = []
    Path(path).write_text(json.dumps(sessions))
    return 0


def resume(broker, path, budget=RESUME_WAIT, poll=3, since=None):
    """Resumes the saved sessions as their relays report them stopped. A
    session that runs again already (a relay that resumed it, or a click in
    the web UI) is left alone. Returns 0, or 1 when some could not be resumed."""
    try:
        todo = {tuple(x) for x in json.loads(Path(path).read_text())}
    except (OSError, ValueError, TypeError):
        return 0
    if not todo:
        return 0
    since = time.time() if since is None else since  # only reports from after the restart count
    deadline, done, failed, posted = time.time() + budget, set(), [], 0
    while todo - done and time.time() < deadline:
        try:
            act = broker.call('/api/activity')
        except (urllib.error.URLError, OSError, ValueError):
            time.sleep(poll)
            continue
        live = set(running(act, since))
        for key in sorted((todo - done) & (stopped(act, since) - live)):
            agent, sid = key
            try:
                broker.call('/api/restarted/resume', {'agent': agent, 'session': sid})
                posted += 1
            except (urllib.error.URLError, OSError, ValueError) as e:
                failed.append('%s %s: %s' % (agent, sid[:8], e))
            done.add(key)
        done |= todo & live  # running again by itself
        if todo - done:
            time.sleep(poll)
    print('Sessions: %d resumed, %d running already, of %d.' % (posted, len(done) - posted - len(failed), len(todo)), flush=True)
    left = sorted(todo - done)
    if left or failed:
        print('Not resumed (use Resume in the web UI):\n  ' + '\n  '.join(failed + ['%s %s' % (a, s[:8]) for a, s in left]),
              file=sys.stderr)
        return 1
    return 0


def main(argv):
    values = env_values('.env')
    broker = Broker(values)
    if len(argv) < 2 or argv[1] not in ('wait', 'save', 'resume'):
        print('usage: agent-restart.py wait | save FILE | resume FILE', file=sys.stderr)
        return 2
    if not broker.token:
        return 0
    if argv[1] == 'wait':
        return wait(broker, float(setting(values, 'UP_WAIT', 30)))
    if argv[1] == 'save':
        return save(broker, argv[2])
    if setting(values, 'UP_RESUME', '1') == '0':
        return 0
    return resume(broker, argv[2])


if __name__ == '__main__':
    sys.exit(main(sys.argv))
