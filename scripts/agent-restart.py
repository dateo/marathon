#!/usr/bin/env python3
"""The agents' restart in ./scripts/up.sh: wait for the team, then resume.

A restart stops every Claude session: a team session in the middle of a turn
loses that turn and its background shells, and the relays only report the
stopped sessions (the web UI offers Resume). up.sh builds first, then:

    agent-restart.py wait          until no team session is in a turn or has
                                   a background shell younger than
                                   UP_SHELL_AGE minutes (default 10; a poll
                                   loop runs for hours, a build or test run
                                   does not), and no spawn waits for your
                                   approval (phei fails one that is open when
                                   it restarts) (GET /api/activity,
                                   /api/phei/teams), at most UP_WAIT minutes
                                   (default 30; 0 does not wait). Fails after
                                   that, and the agents keep running.
    agent-restart.py save FILE     the sessions running now, into FILE, but
                                   not the spawned ones whose team task is
                                   done or failed
    (docker compose up)
    agent-restart.py resume FILE   resumes those of them the restart stopped,
                                   once each relay reports it
                                   (POST /api/restarted/resume), until the
                                   relay reports it running (once more after
                                   RETRY_AFTER seconds); UP_RESUME=0 leaves
                                   them to the web UI's Resume.

Without a broker that answers (the first start, or BROKER_TOKEN unset) there
is nothing to wait for or resume.
"""
import datetime
import json
import os
import re
import subprocess
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path

POLL = 10
RESUME_WAIT = 180  # seconds for the relays to report the stopped sessions
RETRY_AFTER = 30  # seconds for a resumed session to show up as running
TRIES = 2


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


def working(activity, members, now=None, grace=600):
    """The team sessions that work: in a turn, or with a background shell
    younger than grace seconds. The relay reports the youngest shell's start
    (shellsSince); without it, a shell counts as young."""
    now = time.time() if now is None else now
    out = []
    for agent in (activity or {}).get('agents') or []:
        for s in agent.get('sessions') or []:
            if s.get('sessionId') not in members:
                continue
            young = (s.get('shells') or 0) > 0 and now - (s.get('shellsSince') or now) < grace
            if s.get('status') == 'busy' or young:
                what = 'in a turn' if s.get('status') == 'busy' else '%d background shell(s)' % s['shells']
                out.append('%s %s (%s): %s' % (agent.get('agent'), s['sessionId'][:8], s.get('title') or 'untitled', what))
    return sorted(out)


def approvals(teams):
    """The teams' spawns that wait for the user's approval: phei restarts with
    the agents and fails them ("ask again")."""
    open_ = {}
    for view in teams or []:
        for t in view.get('tasks') or []:
            if t.get('status') == 'approval':
                open_[t.get('id')] = '%s: a spawn waits for your approval: %s' % (t.get('fromAgent') or '?', (t.get('title') or '')[:80])
    return sorted(open_.values())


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


SPAWN_WORKTREE = re.compile(r'\.worktrees/(k_[0-9a-f]{16})(?:/|$)')


def finished_spawns(activity, teams):
    """{(agent, session id)} of the spawned sessions whose team task is done or
    failed: the broker would end them anyway (broker/spawnend.go). A session's
    task is its relay's $PHEI_TASK, else the k_ id of its worktree."""
    finished = {t.get('id') for view in teams or [] for t in view.get('tasks') or []
                if t.get('status') in ('done', 'failed')}
    out = set()
    for a in (activity or {}).get('agents') or []:
        for s in a.get('sessions') or []:
            m = SPAWN_WORKTREE.search(s.get('cwd') or '')
            if (s.get('task') or (m.group(1) if m else '')) in finished:
                out.add((a.get('agent'), s.get('sessionId')))
    return out


def stopped(activity, since=0):
    """{(agent, session id)} the relays report as stopped by a restart."""
    return {(a.get('agent'), r.get('sessionId')) for a in fresh(activity, since)
            for r in a.get('restarted') or [] if r.get('sessionId')}


def published_port():
    """Where Docker publishes the running broker's web port ("" if not running)."""
    try:
        return subprocess.run(['docker', 'compose', 'port', 'session-broker', '8791'],
                              capture_output=True, text=True, timeout=20).stdout
    except (OSError, subprocess.SubprocessError):
        return ''


def broker_base(values, port=published_port):
    """The running broker's address: where Docker publishes it, since make up
    reads .env before it recreates the broker and a changed BROKER_BIND is not
    where the old one listens; .env's when it does not run. A wildcard bind is
    reached on loopback."""
    lines = (port() or '').split()
    host, _, num = lines[-1].rpartition(':') if lines else ('', '', '')
    if not host:
        host, num = values.get('BROKER_BIND') or '127.0.0.1', values.get('BROKER_PORT') or '8791'
    if host in ('0.0.0.0', '[::]', '::'):
        host = '127.0.0.1'
    return 'http://%s:%s' % (host, num)


class Broker:
    def __init__(self, values):
        self.token = values.get('BROKER_TOKEN', '')
        self.base = broker_base(values)

    def call(self, path, body=None):
        req = urllib.request.Request(self.base + path, headers={'Authorization': 'Bearer ' + self.token})
        if body is not None:
            req.data = json.dumps(body).encode()
            req.add_header('Content-Type', 'application/json')
            req.add_header('Origin', self.base)  # the web UI's API takes changes from its own origin only
        with urllib.request.urlopen(req, timeout=15) as r:
            return json.load(r)


def wait(broker, minutes, shell_age=10):
    if minutes <= 0:
        return 0
    deadline, last = time.time() + minutes * 60, None
    while True:
        try:
            teams = broker.call('/api/phei/teams')
            busy = working(broker.call('/api/activity'), team_sessions(teams), grace=shell_age * 60) + approvals(teams)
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
        act = broker.call('/api/activity')
        sessions = running(act)
    except (urllib.error.URLError, OSError, ValueError) as e:
        print('Could not reach the broker at %s (%s): the sessions the restart stops will not be resumed;'
              ' use Resume in the web UI.' % (getattr(broker, 'base', '?'), e), file=sys.stderr)
        act, sessions = None, []
    try:
        done = finished_spawns(act, broker.call('/api/phei/teams')) if sessions else set()
    except (urllib.error.URLError, OSError, ValueError):
        done = set()  # without phei's tasks, resume them all
    if done & set(sessions):
        print('Not resuming %d sessions whose team task is finished (Resume in the web UI).'
              % len(done & set(sessions)), flush=True)
    sessions = [s for s in sessions if s not in done]
    Path(path).write_text(json.dumps(sessions))
    return 0


def resume(broker, path, budget=RESUME_WAIT, poll=3, since=None, retry=RETRY_AFTER):
    """Resumes the saved sessions as their relays report them stopped. A
    session that runs again already (a relay that resumed it, or a click in
    the web UI) is left alone. A session counts once its relay reports it
    running: one still stopped retry seconds after its resume is resumed once
    more. Returns 0, or 1 when some could not be resumed."""
    try:
        todo = {tuple(x) for x in json.loads(Path(path).read_text())}
    except (OSError, ValueError, TypeError):
        return 0
    if not todo:
        return 0
    since = time.time() if since is None else since  # only reports from after the restart count
    deadline, done, tries, failed = time.time() + budget, set(), {}, {}
    while todo - done and time.time() < deadline:
        try:
            act = broker.call('/api/activity')
        except (urllib.error.URLError, OSError, ValueError):
            time.sleep(poll)
            continue
        done |= todo & set(running(act, since))
        now = time.time()
        for key in sorted((todo - done) & stopped(act, since)):
            n, at = tries.get(key, (0, 0))
            if n >= TRIES or (n and now - at < retry):
                continue  # not reported running yet
            agent, sid = key
            try:
                broker.call('/api/restarted/resume', {'agent': agent, 'session': sid})
                failed.pop(key, None)
            except (urllib.error.URLError, OSError, ValueError) as e:
                failed[key] = str(e)
            tries[key] = (n + 1, now)
        if todo - done:
            time.sleep(poll)
    resumed = len(done & set(tries))
    again = sum(1 for k in done if tries.get(k, (0, 0))[0] > 1)
    print('Sessions: %d resumed%s, %d running already, of %d.'
          % (resumed, ' (%d at the second try)' % again if again else '', len(done) - resumed, len(todo)), flush=True)
    left = sorted(todo - done)
    if left:
        print('Not resumed (use Resume in the web UI):\n  ' + '\n  '.join(
            '%s %s%s' % (a, s[:8], ': ' + failed[(a, s)] if (a, s) in failed else '') for a, s in left), file=sys.stderr)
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
        return wait(broker, float(setting(values, 'UP_WAIT', 30)), float(setting(values, 'UP_SHELL_AGE', 10)))
    if argv[1] == 'save':
        return save(broker, argv[2])
    if setting(values, 'UP_RESUME', '1') == '0':
        return 0
    return resume(broker, argv[2])


if __name__ == '__main__':
    sys.exit(main(sys.argv))
