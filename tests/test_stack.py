#!/usr/bin/env python3
"""Smoke tests requiring only Python, bash and optionally PyYAML."""
import ast
import datetime
import importlib.util
import json
from unittest import mock
import io
import os
import re
import sys
import shlex
import shutil
from pathlib import Path
import subprocess
import tempfile
import threading
import time
import unittest
import unittest.mock

ROOT = Path(__file__).resolve().parents[1]
module_spec = importlib.util.spec_from_file_location('claude_identity', ROOT / 'agents/claude-identity.py')
identity_module = importlib.util.module_from_spec(module_spec)
module_spec.loader.exec_module(identity_module)


def generated_stack(env_text='USER_NAME=dev\n', mounts=None):
    """compose.yaml with the agents scripts/agents-config.py writes for env_text,
    each generated service resolved against its template as Compose's extends
    does (environment merged, volumes appended). Returns (compose, .env text)."""
    import copy
    import yaml
    with tempfile.TemporaryDirectory() as tmp:
        env = Path(tmp) / '.env'
        env.write_text(env_text + f'LOCAL_REPOS_DIR={tmp}/local\n')
        if mounts is not None:
            (Path(tmp) / 'agent-mounts.yaml').write_text(mounts)
        subprocess.run(['python3', str(ROOT / 'scripts/agents-config.py'), str(env)], check=True, capture_output=True)
        generated = yaml.safe_load((Path(tmp) / 'compose.agents.yaml').read_text())
        env_out = env.read_text()
    base = yaml.safe_load((ROOT / 'compose.yaml').read_text())
    files = re.findall(r'(?m)^COMPOSE_FILE=(.*)$', env_out)
    if files and 'compose.docker.yaml' in files[-1].split(':'):
        # dind and docker-gate are new services: nothing of compose.yaml to merge.
        docker = yaml.safe_load((ROOT / 'compose.docker.yaml').read_text())
        base = {**base, 'services': {**base['services'], **docker['services']},
                'networks': {**base['networks'], **docker['networks']},
                'volumes': {**(base.get('volumes') or {}), **(docker.get('volumes') or {})}}
    if files and 'compose.ios.yaml' in files[-1].split(':'):
        # xtools-mcp is a new service too.
        ios = yaml.safe_load((ROOT / 'compose.ios.yaml').read_text())
        base = {**base, 'services': {**base['services'], **ios['services']},
                'volumes': {**(base.get('volumes') or {}), **(ios.get('volumes') or {})}}
    services = dict(base['services'])
    for name, svc in (generated.get('services') or {}).items():
        if 'extends' in svc:
            assert svc['extends']['file'] == 'compose.yaml', svc
            merged = copy.deepcopy(base['services'][svc['extends']['service']])
            merged.update({k: v for k, v in svc.items() if k not in ('extends', 'environment', 'volumes')})
            merged['environment'] = {**merged.get('environment', {}), **svc.get('environment', {})}
            merged['volumes'] = merged.get('volumes', []) + svc.get('volumes', [])
            merged['extends'] = svc['extends']
            services[name] = merged
        else:  # an addition to a service of compose.yaml (session-broker, qemu-mcp)
            cur = dict(services[name])
            cur['environment'] = {**cur.get('environment', {}), **(svc.get('environment') or {})}
            for key in ('volumes', 'devices', 'group_add'):
                if key in svc:
                    cur[key] = cur.get(key, []) + svc[key]
            cur.update({k: v for k, v in svc.items() if k not in ('environment', 'volumes', 'devices', 'group_add')})
            services[name] = cur
    return {**base, 'services': services, 'volumes': {**(base.get('volumes') or {}), **(generated.get('volumes') or {})}}, env_out


class IdentityTests(unittest.TestCase):
    def test_account_modes_and_no_credentials(self):
        with tempfile.TemporaryDirectory() as tmp:
            home = Path(tmp)
            (home / '.claude.json').write_text(json.dumps({'oauthAccount': {
                'emailAddress': 'developer@example.org',
                'organizationName': 'Engineering',
            }, 'secretValue': 'do-not-expose'}))
            for mode, expected in [('email', 'developer@example.org'),
                                   ('localpart', 'developer'),
                                   ('organization', 'Engineering'),
                                   ('manual', 'review')]:
                env = {'AGENT_ID': 'agent-1', 'AGENT_FALLBACK_LABEL': 'review',
                       'AGENT_DISPLAY_MODE': mode}
                data = identity_module.identity(home=home, environ=env)
                self.assertEqual(data['label'], expected)
                self.assertNotIn('do-not-expose', str(data))

    def test_agent_color_is_stable_and_readable_with_its_foreground(self):
        def luminance(hex_color):
            def channel(value):
                value /= 255
                return value / 12.92 if value <= 0.03928 else ((value + 0.055) / 1.055) ** 2.4
            r, g, b = (int(hex_color[i:i + 2], 16) for i in (1, 3, 5))
            return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b)

        colors = [identity_module.color(f'agent-{i}') for i in range(1, 6)]
        self.assertEqual(len(set(colors)), 5)
        # The design system's chart-1 ... chart-5, as in stackctl and the web inbox.
        self.assertEqual(colors, ['#5C95F2', '#3CC7B4', '#F0A536', '#E27AB8', '#8FA0F0'])
        fg = luminance(identity_module.AGENT_FOREGROUND)
        for color in colors:
            self.assertRegex(color, r'^#[0-9A-F]{6}$')
            light, dark = max(luminance(color), fg), min(luminance(color), fg)
            self.assertGreaterEqual((light + 0.05) / (dark + 0.05), 4.5)
        # Unknown ids still resolve, and the id survives into the metadata.
        self.assertIn(identity_module.color('claude'), colors)
        env = {'AGENT_ID': 'agent-3', 'AGENT_DISPLAY_MODE': 'manual'}
        self.assertEqual(identity_module.identity(environ=env)['color'], colors[2])

    def test_local_agents_have_their_own_readable_colour(self):
        def luminance(hex_color):
            def channel(value):
                value /= 255
                return value / 12.92 if value <= 0.03928 else ((value + 0.055) / 1.055) ** 2.4
            r, g, b = (int(hex_color[i:i + 2], 16) for i in (1, 3, 5))
            return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b)

        locals_ = [identity_module.color(f'agent-local-{i}') for i in range(1, 4)]
        # The design system's chart-6 ... chart-8, as in stackctl and the web UI.
        self.assertEqual(locals_, ['#93C45A', '#EE8C70', '#9AA6B8'])
        self.assertNotIn(identity_module.color('agent-local-1'), [identity_module.color(f'agent-{i}') for i in range(1, 6)])
        fg = luminance(identity_module.AGENT_FOREGROUND)
        for color in locals_:
            self.assertGreaterEqual((luminance(color) + 0.05) / (fg + 0.05), 4.5)

    def test_tmux_conf_keeps_literal_hash_out_of_run_shell(self):
        """tmux format-expands run-shell args: a literal '#F' becomes window flags."""
        conf = (ROOT / 'agents/tmux.conf').read_text()
        run_shell = [l for l in conf.splitlines() if l.startswith('run-shell')]
        self.assertTrue(run_shell)
        for line in run_shell:
            # '#' must be either absent or doubled; a bare one is silently mangled.
            self.assertNotRegex(line, r'(?<!#)#(?!#)',
                                f'unescaped # in run-shell: {line}')
        out = subprocess.run(
            ['python3', str(ROOT / 'agents/claude-identity.py'), '--tmux-style'],
            capture_output=True, text=True,
            env={**os.environ, 'AGENT_ID': 'agent-4', 'HOME': '/nonexistent'})
        self.assertEqual(out.returncode, 0, out.stderr)
        self.assertEqual(out.stdout.strip(),
                         f'bg={identity_module.color("agent-4")},fg=#0A1222')

    def test_malformed_metadata_is_safe(self):
        with tempfile.TemporaryDirectory() as tmp:
            home = Path(tmp)
            (home / '.claude.json').write_text('{broken')
            # No AGENT_* from the host: inside an agent they set the label.
            self.assertEqual(identity_module.identity(home=home, environ={})['label'], 'claude')
            (home / '.claude.json').write_text(json.dumps({'oauthAccount': {
                'emailAddress': 'danger\x1b]1337;evil#(curl)' }}))
            label = identity_module.identity(home=home, environ={})['label']
            self.assertNotIn('\x1b', label)
            self.assertNotIn('#', label)
            self.assertNotIn('(', label)


class SharedSkillTests(unittest.TestCase):
    def test_add_remove_and_preserve_agent_local_skills(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            shared = root / 'shared'
            private = root / 'home' / '.claude' / 'skills'
            shared.mkdir()
            private.mkdir(parents=True)
            script = root / 'sync-skills.sh'
            script.write_text((ROOT / 'agents/sync-skills.sh').read_text().replace(
                'source_dir=/opt/claude-shared-skills', f'source_dir={shared}'))
            def sync():
                subprocess.run(['bash', str(script)], check=True,
                               env={**os.environ, 'HOME': str(root/'home')},
                               stdout=subprocess.PIPE, stderr=subprocess.PIPE)
            (shared / 'sample').mkdir()
            (shared / 'sample' / 'SKILL.md').write_text('---\nname: sample\ndescription: demo\n---\n')
            (shared / 'local').mkdir()
            (shared / 'local' / 'SKILL.md').write_text('shared version')
            (private / 'local').mkdir()
            (private / 'local' / 'SKILL.md').write_text('private version')
            sync()
            self.assertTrue((private / 'sample').is_symlink())
            self.assertEqual((private / 'sample' / 'SKILL.md').read_text().splitlines()[1], 'name: sample')
            self.assertFalse((private / 'local').is_symlink())
            self.assertEqual((private / 'local' / 'SKILL.md').read_text(), 'private version')
            (shared / 'sample' / 'SKILL.md').unlink()
            sync()
            self.assertFalse((private / 'sample').exists())
            self.assertFalse((private / 'sample').is_symlink())
            self.assertEqual((private / 'local' / 'SKILL.md').read_text(), 'private version')


class ComposeTests(unittest.TestCase):
    def test_agent_mounts(self):
        try:
            import yaml
        except ImportError:
            self.skipTest('PyYAML not installed')
        compose = yaml.safe_load((ROOT / 'compose.yaml').read_text())
        # The shared mounts live on agent-base; every agent extends it.
        base = compose['services']['agent-base']['volumes']
        matching = [m for m in base if isinstance(m, dict)
                    and m.get('target') == '/opt/claude-shared-skills']
        self.assertEqual(len(matching), 1)
        self.assertTrue(matching[0]['read_only'])
        self.assertFalse([n for n in compose['services'] if re.fullmatch(r'claude-(local-)?\d+', n)],
                         'the agents are generated, not listed in compose.yaml')

    def test_web_editable_env_keys_match_in_broker_and_worker(self):
        # The broker and the host worker each refuse a web change to a key that
        # decides what the host mounts or runs: both must hold the same list.
        def keys(path):
            text = (ROOT / path).read_text()
            block = re.search(r'var webEditableKeys = map\[string\]bool\{(.*?)\n\}', text, re.S).group(1)
            pattern = re.search(r'var webEditablePattern = regexp\.MustCompile\(`([^`]*)`\)', text).group(1)
            return sorted(re.findall(r'"([A-Z0-9_]+)": true', block)), pattern
        broker, worker = keys('broker/envadmin.go'), keys('tui/envreport.go')
        self.assertTrue(broker[0])
        self.assertEqual(broker, worker)

    def test_agents_do_not_share_the_host_go_build_cache(self):
        # The host's `go build` (make, stackctl) links objects from its GOCACHE:
        # an agent must never be able to write there.
        text = (ROOT / 'compose.yaml').read_text()
        self.assertNotIn('HOST_GOCACHE', text)
        self.assertNotIn('HOST_GOCACHE', (ROOT / '.env.example').read_text())
        try:
            import yaml
        except ImportError:
            self.skipTest('PyYAML not installed')
        compose = yaml.safe_load(text)
        for name, service in compose['services'].items():
            for m in service.get('volumes') or []:
                target = m.get('target', '') if isinstance(m, dict) else str(m)
                self.assertNotIn('.cache/go-build', target, name)

    def test_any_number_of_agents(self):
        try:
            import yaml  # noqa: F401
        except ImportError:
            self.skipTest('PyYAML not installed')
        compose, _ = generated_stack('USER_NAME=dev\nAGENT_COUNT=7\nLOCAL_AGENT_COUNT=3\n')
        agents = sorted(n for n in compose['services'] if re.fullmatch(r'claude-(local-)?\d+', n))
        self.assertEqual(agents, sorted([f'claude-{i}' for i in range(1, 8)] + [f'claude-local-{i}' for i in range(1, 4)]))
        for i in range(1, 8):
            service = compose['services'][f'claude-{i}']
            self.assertEqual(service['extends']['service'], 'agent-base')
            self.assertEqual(service['environment']['AGENT_ID'], f'agent-{i}')
            self.assertEqual(service['profiles'], ['agents'])
            self.assertIn(f'claude_{i}_home:/home/${{USER_NAME:-developer}}', service['volumes'])
            self.assertIn(f'claude_{i}_home', compose['volumes'])
        broker = compose['services']['session-broker']['environment']
        for i in range(1, 4):
            self.assertEqual(broker[f'LLM_TOKEN_LOCAL_{i}'], f'${{LLM_TOKEN_LOCAL_{i}:-}}')

    def test_old_profile_becomes_agent_count(self):
        try:
            import yaml  # noqa: F401
        except ImportError:
            self.skipTest('PyYAML not installed')
        compose, env = generated_stack('USER_NAME=dev\n# Number of Claude instances (1..5). Set instances-1 ... instances-5; default 2.\n'
                                       'COMPOSE_PROFILES=instances-4\n')
        self.assertIn('\nAGENT_COUNT=4\n', env)
        self.assertNotIn('instances-', env)
        self.assertIn('\nCOMPOSE_PROFILES=agents\n', env)
        self.assertIn('\nCOMPOSE_FILE=compose.yaml:compose.agents.yaml\n', env)
        self.assertIn('claude-4', compose['services'])
        self.assertNotIn('claude-5', compose['services'])

    def test_no_agents_at_all(self):
        try:
            import yaml  # noqa: F401
        except ImportError:
            self.skipTest('PyYAML not installed')
        compose, _ = generated_stack('USER_NAME=dev\nAGENT_COUNT=0\nLOCAL_AGENT_COUNT=0\n')
        self.assertFalse([n for n in compose['services'] if n.startswith('claude-')])

    def test_bad_count_stops_the_script(self):
        with tempfile.TemporaryDirectory() as tmp:
            env = Path(tmp) / '.env'
            env.write_text('AGENT_COUNT=lots\n')
            run = subprocess.run(['python3', str(ROOT / 'scripts/agents-config.py'), str(env)], capture_output=True, text=True)
            self.assertNotEqual(run.returncode, 0)
            self.assertIn('AGENT_COUNT must be a number', run.stderr)
            self.assertFalse((Path(tmp) / 'compose.agents.yaml').exists())

    def test_extra_mounts_reach_every_agent_but_no_local_one(self):
        try:
            import yaml  # noqa: F401
        except ImportError:
            self.skipTest('PyYAML not installed')
        mounts = ('# mine\n- type: bind\n  source: ${HOME}/src/github.com\n  target: /home/${USER_NAME:-developer}/src/github.com\n'
                  '  bind:\n    create_host_path: false\n')
        compose, _ = generated_stack('USER_NAME=dev\nAGENT_COUNT=3\n', mounts)
        for i in range(1, 4):
            extra = [m for m in compose['services'][f'claude-{i}']['volumes'] if isinstance(m, dict) and m['target'].endswith('/src/github.com')]
            self.assertEqual(len(extra), 1, i)
            self.assertFalse(extra[0]['bind']['create_host_path'])
        local = [m for m in compose['services']['claude-local-1']['volumes'] if isinstance(m, dict) and m['target'].endswith('/src/github.com')]
        self.assertEqual(local, [])

    def test_qemu_mcp_gets_the_agents_folders_not_their_files(self):
        try:
            import yaml  # noqa: F401
        except ImportError:
            self.skipTest('PyYAML not installed')
        with tempfile.TemporaryDirectory() as tmp:
            Path(tmp, 'repos').mkdir()
            Path(tmp, 'kubeconfig').write_text('secret')
            mounts = (f'- type: bind\n  source: {tmp}/repos\n  target: /home/${{USER_NAME:-developer}}/src/github.com\n'
                      f'- type: bind\n  source: ${{KUBE_DIR}}/kubeconfig\n  target: /home/dev/.kube/config\n  read_only: true\n'
                      f'- {tmp}/missing:/home/dev/missing\n'
                      f'- ${{NOT_SET}}/x:/home/dev/x\n')
            compose, _ = generated_stack(f'USER_NAME=dev\nAGENT_COUNT=1\nKUBE_DIR={tmp}\n', mounts)
        qemu = compose['services']['qemu-mcp']
        targets = [m['target'] for m in qemu['volumes'] if isinstance(m, dict)]
        self.assertIn('/home/${USER_NAME:-developer}/src/github.com', targets)
        self.assertNotIn('/home/dev/.kube/config', targets)
        self.assertEqual(qemu['environment']['QEMU_ROOTS'],
                         '${REPOS_TARGET:-/home/${USER_NAME:-developer}/src/repos}:/home/${USER_NAME:-developer}/src/github.com')
        # Every agent still gets all four.
        self.assertEqual(len([m for m in compose['services']['claude-1']['volumes'] if isinstance(m, (dict, str)) and 'home/dev/' in str(m)]), 3)

    def test_qemu_mcp_gets_kvm_when_the_host_has_it(self):
        spec = importlib.util.spec_from_file_location('agents_config', ROOT / 'scripts/agents-config.py')
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        self.assertEqual(mod.qemu_text('', {}, None), [])
        lines = mod.qemu_text('', {}, 993)
        self.assertEqual(lines, ['  qemu-mcp:', '    devices:', '      - /dev/kvm:/dev/kvm', '    group_add:', '      - "993"'])
        self.assertEqual(mod.expand('${A:-${B:-/x}}/y', {}), '/x/y')
        self.assertIsNone(mod.expand('${UNSET_FOR_SURE_1}/y', {}))
        with tempfile.TemporaryDirectory() as tmp:
            dev = Path(tmp) / 'kvm'
            mod.KVM_DEVICE = dev
            self.assertIsNone(mod.kvm_group())
            dev.write_text('')
            self.assertEqual(mod.kvm_group(), dev.stat().st_gid)

    def test_qemu_mcp_service(self):
        try:
            import yaml
        except ImportError:
            self.skipTest('PyYAML not installed')
        compose = yaml.safe_load((ROOT / 'compose.yaml').read_text())
        qemu = compose['services']['qemu-mcp']
        self.assertEqual(qemu['user'], '${HOST_UID:-1000}:${HOST_GID:-1000}')
        self.assertEqual(qemu['networks'], ['mcp-net'])
        self.assertEqual(qemu['cap_drop'], ['ALL'])
        self.assertNotIn('ports', qemu)
        self.assertNotIn('privileged', qemu)
        self.assertIn('MCP_GATEWAY_KEY', qemu['environment'])
        self.assertIn('qemu-mcp', compose['services']['agent-base']['depends_on'])
        self.assertNotIn('qemu-mcp', compose['services']['local-agent-base']['depends_on'])
        servers = {s['name']: s for s in json.loads((ROOT / 'config/mcp-servers.default.json').read_text())['servers']}
        self.assertEqual(servers['qemu']['config']['url'], 'http://qemu-mcp:8000/mcp')
        self.assertEqual(servers['qemu']['config']['headers']['Authorization'], 'Bearer ${MCP_GATEWAY_KEY}')

    def test_warns_about_agents_in_the_override_that_do_not_run(self):
        with tempfile.TemporaryDirectory() as tmp:
            env = Path(tmp) / '.env'
            env.write_text('AGENT_COUNT=2\nLOCAL_AGENT_COUNT=0\n')
            (Path(tmp) / 'compose.override.yaml').write_text('services:\n  claude-2:\n    volumes: []\n  claude-5:\n    volumes: []\n')
            run = subprocess.run(['python3', str(ROOT / 'scripts/agents-config.py'), str(env)], capture_output=True, text=True, check=True)
            self.assertIn('names claude-5, which do not run', run.stderr)
            self.assertNotIn('claude-2', run.stderr)

    def test_compose_file_keeps_the_override(self):
        with tempfile.TemporaryDirectory() as tmp:
            env = Path(tmp) / '.env'
            env.write_text(f'LOCAL_AGENT_COUNT=0\n')
            (Path(tmp) / 'compose.override.yaml').write_text('services: {}\n')
            for _ in range(2):
                subprocess.run(['python3', str(ROOT / 'scripts/agents-config.py'), str(env)], check=True, capture_output=True)
            text = env.read_text()
            self.assertEqual(text.count('COMPOSE_FILE='), 1)
            self.assertIn('COMPOSE_FILE=compose.yaml:compose.agents.yaml:compose.override.yaml\n', text)


class AgentWorkingDirTests(unittest.TestCase):
    """The image's WORKDIR is the default repos path; with another REPOS_TARGET it
    is an empty folder owned by root, and a session started there cannot write."""

    def test_agents_start_where_their_work_is_mounted(self):
        try:
            import yaml  # noqa: F401
        except ImportError:
            self.skipTest('PyYAML not installed')
        compose, _ = generated_stack('USER_NAME=dev\nAGENT_COUNT=1\nLOCAL_AGENT_COUNT=1\n')
        repos = compose['services']['claude-1']
        target = next(v['target'] for v in repos['volumes'] if isinstance(v, dict) and v.get('target', '').endswith('src/repos}'))
        self.assertEqual(repos['working_dir'], target)
        local = compose['services']['claude-local-1']
        workspace = next(v['target'] for v in local['volumes'] if isinstance(v, dict) and v.get('target', '').endswith('/src/local'))
        self.assertEqual(local['working_dir'], workspace)


class LocalAgentComposeTests(unittest.TestCase):
    """claude-local-1 runs Claude Code on our vLLM through the broker, on a network
    with no route out; it reaches only the broker and phei (phase 1)."""

    def compose(self):
        try:
            import yaml  # noqa: F401
        except ImportError:
            self.skipTest('PyYAML not installed')
        return generated_stack()[0]

    def local(self):
        return self.compose()['services']['claude-local-1']

    def test_local_net_is_internal(self):
        self.assertIs(self.compose()['networks']['local-net']['internal'], True)

    def test_local_agent_only_on_local_net(self):
        services = self.compose()['services']
        self.assertEqual(services['claude-local-1']['networks'], ['local-net'])
        for name in ('session-broker', 'phei'):
            self.assertEqual(sorted(services[name]['networks']), ['local-net', 'mcp-net'], name)
        on_local = sorted(n for n, s in services.items() if 'local-net' in (s.get('networks') or []))
        self.assertEqual(on_local, ['claude-local-1', 'local-agent-base', 'phei', 'session-broker'])

    def test_shared_local_template_works_like_the_agents(self):
        services = self.compose()['services']
        base = services['local-agent-shared-base']
        self.assertEqual(base['networks'], services['agent-base']['networks'])  # mcp-net: internet, bridges
        # Short entries carry ${VAR:?…} with colons: match the whole entry.
        entries = [m['target'] if isinstance(m, dict) else m for m in base['volumes']]
        for want in ('/.ssh', '/.kube', '/src/local', '/src/repos'):
            self.assertTrue([e for e in entries if want in e], want)
        self.assertTrue([e for e in entries if '/etc/claude-stack' in e])  # the stack MCP list
        env = base['environment']
        self.assertNotIn('VLLM_API_KEY', env)
        self.assertEqual(env['ANTHROPIC_BASE_URL'], 'http://session-broker:8790/llm')
        self.assertEqual(env['STACK_LOCAL_ACCESS'], 'shared')
        self.assertEqual(str(env['STACK_LOCAL_MODEL']), '1')
        self.assertIn('GITLAB_PERSONAL_ACCESS_TOKEN', env)

    def test_local_agent_environment(self):
        env = self.local()['environment']
        want = {
            'ANTHROPIC_BASE_URL': 'http://session-broker:8790/llm',
            'ANTHROPIC_AUTH_TOKEN': '${LLM_TOKEN_LOCAL_1:-}',
            'CLAUDE_CODE_MAX_OUTPUT_TOKENS': '4096',
            # "local" is unknown to Claude Code, which then assumes 1M tokens of context.
            'CLAUDE_CODE_MAX_CONTEXT_TOKENS': '32768',
            'CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC': '1',
            'STACK_LOCAL_MODEL': '1',
            'PHEI_URL': 'http://phei:7777',
            'PHEI_AGENT': 'claude-local-1',
            'PHEI_TOKEN': '${PHEI_TOKEN_LOCAL_1:-}',
        }
        for key in ('ANTHROPIC_MODEL', 'ANTHROPIC_DEFAULT_HAIKU_MODEL', 'ANTHROPIC_DEFAULT_SONNET_MODEL',
                    'ANTHROPIC_DEFAULT_OPUS_MODEL', 'CLAUDE_CODE_SUBAGENT_MODEL'):
            want[key] = 'local'
        for key, value in want.items():
            self.assertEqual(str(env.get(key)), value, key)
        for key in ('VLLM_API_KEY', 'GITLAB_PERSONAL_ACCESS_TOKEN', 'GITLAB_TOKEN', 'SONARQUBE_TOKEN',
                    'SENTRY_AUTH_TOKEN', 'GITHUB_PERSONAL_ACCESS_TOKEN'):
            self.assertNotIn(key, env)
        # No bridges to reach: the broker's hooks and relay take the agent's own token.
        self.assertNotIn('MCP_GATEWAY_KEY', env)

    def test_only_the_broker_holds_the_vllm_key(self):
        holders = [n for n, s in self.compose()['services'].items()
                   if 'VLLM_API_KEY' in (s.get('environment') or {})]
        self.assertEqual(holders, ['session-broker'])

    def test_local_agent_mounts(self):
        mounts = self.local()['volumes']
        targets = [m['target'] if isinstance(m, dict) else m.split(':')[1] for m in mounts]
        skills = [m for m in mounts if isinstance(m, dict) and m.get('target') == '/opt/claude-shared-skills']
        self.assertEqual(len(skills), 1)
        self.assertTrue(skills[0]['read_only'])
        self.assertTrue(any(t.endswith('/src/local') for t in targets), targets)
        for bad in ('.ssh', '.kube', 'env.sh', 'src/repos', 'src/github.com', '/etc/claude-stack'):
            self.assertFalse([t for t in targets if t.endswith(bad)], bad)

    def test_local_agent_depends_only_on_broker_and_phei(self):
        self.assertEqual(sorted(self.local()['depends_on']), ['phei', 'session-broker'])

    def test_local_agent_runs_with_the_agents(self):
        self.assertEqual(self.local()['profiles'], ['agents'])

    def test_broker_state_volume(self):
        self.assertIn('broker_state:/var/lib/session-broker', self.compose()['services']['session-broker']['volumes'])

    def test_entrypoint_removes_the_old_browser_plugin_and_installs_none(self):
        # The browsers come from the stack MCP list, through the broker's live view.
        text = (ROOT / 'agents/agent-entrypoint.sh').read_text()
        self.assertIn('claude plugin uninstall shared-browser-tools@docker-local', text)
        self.assertNotIn('claude plugin install shared-browser-tools', text)
        self.assertNotIn('claude-marketplace', (ROOT / 'agents/Dockerfile').read_text())

    def test_plugins_are_pinned_and_skip_the_local_agents(self):
        # Local marketplaces pinned by commit, installed at start for the agents
        # STACK_PLUGINS names; pstack's routing hook off.
        docker = (ROOT / 'agents/Dockerfile').read_text()
        for arg in ('PSTACK_REF', 'ANTHROPIC_PLUGINS_REF', 'ANTHROPIC_SKILLS_REF', 'CONTEXT_MODE_REF'):
            self.assertRegex(docker, arg + r'=[0-9a-f]{40}\n')
        # context-mode needs Node 24.15 or newer.
        self.assertIn('FROM ${DOCKER_REGISTRY}/node:24-bookworm-slim\n', docker)
        self.assertIn('fetch -q --depth 1 "https://github.com/$repo" "$ref"', docker)
        self.assertRegex(docker, r'GOPLS_VERSION=v\d+\.\d+\.\d+\n')
        self.assertIn('COPY --from=gopls /out/gopls /usr/local/bin/gopls', docker)
        entry = (ROOT / 'agents/agent-entrypoint.sh').read_text()
        self.assertIn('claude plugin install "$plugin@$market"', entry)
        self.assertIn('claude plugin uninstall "$plugin@$market"', entry)
        compose = (ROOT / 'compose.yaml').read_text()
        agent_env = compose.split('x-agent-env:', 1)[1].split('\nx-', 1)[0]
        self.assertIn('STACK_PLUGINS: ${STACK_PLUGINS-pstack gopls-lsp typescript-lsp frontend-design anthropic-skills context-mode}', agent_env)
        self.assertIn('PSTACK_SESSION_HOOK: ${PSTACK_SESSION_HOOK:-off}', agent_env)
        local_env = compose.split('environment: &local-env', 1)[1].split('networks:', 1)[0]
        self.assertNotIn('STACK_PLUGINS', local_env)

    def test_plugin_market_keeps_only_the_named_plugins(self):
        tool = ROOT / 'agents/plugin-market.py'
        with tempfile.TemporaryDirectory() as tmp:
            src, dst = Path(tmp) / 'src', Path(tmp) / 'stack-x'
            for rel in ('plugins/a/x', 'plugins/b/x', 'skills/s1', 'skills/s2'):
                (src / rel).mkdir(parents=True)
            (src / '.claude-plugin').mkdir()
            (src / '.claude-plugin/marketplace.json').write_text(json.dumps({'name': 'claude-plugins-official', 'renames': {}, 'plugins': [
                {'name': 'a', 'source': './plugins/a'}, {'name': 'b', 'source': './plugins/b'},
                {'name': 'ext', 'source': {'source': 'url', 'url': 'https://example.org/x.git'}}]}))
            (src / 'LICENSE').write_text('l')
            subprocess.run([sys.executable, '-I', str(tool), str(src), str(dst), 'abc', 'a', 'mine=s1'], check=True)
            market = json.loads((dst / '.claude-plugin/marketplace.json').read_text())
            self.assertEqual(market['name'], 'stack-x')  # never the upstream name
            self.assertNotIn('renames', market)
            self.assertEqual([p['name'] for p in market['plugins']], ['a', 'mine'])
            self.assertEqual(market['plugins'][1]['skills'], ['./skills/s1'])
            self.assertTrue((dst / 'plugins/a/x').is_dir())
            self.assertFalse((dst / 'plugins/b').exists())
            self.assertFalse((dst / 'skills/s2').exists())
            self.assertEqual((dst / '.stack-ref').read_text(), 'abc\n')
            self.assertTrue((dst / 'LICENSE').is_file())
            bad = subprocess.run([sys.executable, '-I', str(tool), str(src), str(Path(tmp) / 'y'), 'abc', 'ext'], capture_output=True, text=True)
            self.assertNotEqual(bad.returncode, 0)

    def test_context7_is_in_the_shipped_mcp_list(self):
        servers = {s['name']: s for s in json.loads((ROOT / 'config/mcp-servers.default.json').read_text())['servers']}
        self.assertEqual(servers['context7']['config'], {'type': 'http', 'url': 'https://mcp.context7.com/mcp'})

    def test_browser_mcps_go_through_the_broker(self):
        servers = {s['name']: s for s in json.loads((ROOT / 'config/mcp-servers.default.json').read_text())['servers']}
        for name in ('playwright', 'chrome-devtools'):
            cfg = servers[name]['config']
            self.assertEqual(cfg['url'], f'http://session-broker:8790/browser/{name}/mcp')
            self.assertEqual(cfg['headersHelper'], 'exec phei mcp-headers')  # names the Claude process
            # The agent's own hook token: the broker takes no shared key.
            self.assertEqual(cfg['headers']['Authorization'], 'Bearer ${BROKER_HOOK_TOKEN}')

    def test_setup_and_up_prepare_the_agents(self):
        # Without LOCAL_REPOS_DIR the bind mount fails, and without compose.agents.yaml
        # there are no agents: both scripts run agents-config.py before Compose.
        for script in ('scripts/setup.sh', 'scripts/up.sh'):
            text = (ROOT / script).read_text()
            self.assertIn('scripts/agents-config.py', text, script)
            self.assertLess(text.index('agents-config.py'), text.index('phei-config.py'), script)
        up = (ROOT / 'scripts/up.sh').read_text()
        self.assertLess(up.index('agents-config.py'), up.index('docker compose up'))

    def test_up_reads_what_agents_config_wrote(self):
        # agents-config.py adds compose.docker.yaml to COMPOSE_FILE in .env; Compose
        # must get that, not the COMPOSE_FILE read before it ran (else "refers to
        # undefined network docker-net"). A COMPOSE_FILE from the shell still wins.
        up = (ROOT / 'scripts/up.sh').read_text()
        lines = up.splitlines()
        cfg = next(i for i, l in enumerate(lines) if l.startswith('python3 scripts/agents-config.py'))
        reload_at = next(i for i, l in enumerate(lines) if i > cfg and l.strip() == 'export_env_file .env')
        self.assertLess(reload_at, next(i for i, l in enumerate(lines) if l.startswith('docker compose up')))
        start = up.index('generated_keys=(')
        keys = up[start:up.index(')', start)]
        for key in ('COMPOSE_FILE', 'COMPOSE_PROFILES', 'AGENT_COUNT', 'LOCAL_AGENT_COUNT', 'DOCKER_GATE_TOKEN', 'BROKER_HOOK_SECRET'):
            self.assertIn(key, keys)
        # The same steps, run: the value from .env is read again, the shell's kept.
        with tempfile.TemporaryDirectory() as tmp:
            env = Path(tmp) / '.env'
            env.write_text('COMPOSE_FILE=compose.yaml\nAGENT_COUNT=2\n')
            body = up[start:up.index('# The settings as Compose')] + (
                f'export_env_file {env}\n'
                f'printf "COMPOSE_FILE=compose.yaml:compose.docker.yaml\\nAGENT_COUNT=3\\n" > {env}\n'
                'for key in "${generated_keys[@]}"; do\n'
                '  [[ " ${from_shell[*]} " == *" $key "* ]] || unset "$key"\n'
                'done\n'
                f'export_env_file {env}\n'
                'echo "$COMPOSE_FILE $AGENT_COUNT"\n')
            clean = {k: v for k, v in os.environ.items() if k not in ('COMPOSE_FILE', 'AGENT_COUNT')}
            out = subprocess.run(['bash', '-c', 'source scripts/common.sh\n' + body], cwd=ROOT, env=clean,
                                 capture_output=True, text=True, check=True).stdout.strip()
            self.assertEqual(out, 'compose.yaml:compose.docker.yaml 3')
            out = subprocess.run(['bash', '-c', 'source scripts/common.sh\n' + body], cwd=ROOT,
                                 env={**clean, 'AGENT_COUNT': '5'}, capture_output=True, text=True, check=True).stdout.strip()
            self.assertEqual(out, 'compose.yaml:compose.docker.yaml 5')

    def test_agents_config_adds_tokens_once(self):
        with tempfile.TemporaryDirectory() as tmp:
            env = Path(tmp) / '.env'
            repos = Path(tmp) / 'local-repos'
            env.write_text(f'USER_NAME=dev\nLOCAL_AGENT_COUNT=2\nLOCAL_REPOS_DIR={repos}\n')
            for _ in range(2):
                subprocess.run(['python3', str(ROOT / 'scripts/agents-config.py'), str(env)], check=True, capture_output=True)
            text = env.read_text()
            for i in (1, 2):
                self.assertEqual(len(re.findall(rf'(?m)^LLM_TOKEN_LOCAL_{i}=llm_\S{{20,}}$', text)), 1)
            self.assertEqual(env.stat().st_mode & 0o777, 0o600)
            self.assertTrue(repos.is_dir())

    def test_agents_config_writes_the_web_push_key_once(self):
        # broker/webpush.go reads a P-256 private key: 32 bytes, base64url, 1 <= k < n.
        import base64
        order = 0xFFFFFFFF00000000FFFFFFFFFFFFFFFFBCE6FAADA7179E84F3B9CAC2FC632551
        with tempfile.TemporaryDirectory() as tmp:
            env = Path(tmp) / '.env'
            env.write_text(f'USER_NAME=dev\nAGENT_COUNT=1\nLOCAL_AGENT_COUNT=0\nBROKER_WEBPUSH_PRIVATE_KEY=\n')
            for _ in range(2):
                subprocess.run(['python3', str(ROOT / 'scripts/agents-config.py'), str(env)], check=True, capture_output=True)
            keys = re.findall(r'(?m)^BROKER_WEBPUSH_PRIVATE_KEY=([A-Za-z0-9_-]{43})$', env.read_text())
            self.assertEqual(len(keys), 1)  # filled in where the empty line was, kept on the second run
            raw = base64.urlsafe_b64decode(keys[0] + '=')
            self.assertEqual(len(raw), 32)
            self.assertTrue(0 < int.from_bytes(raw, 'big') < order)
        up = (ROOT / 'scripts/up.sh').read_text()
        self.assertIn('BROKER_WEBPUSH_PRIVATE_KEY', up[up.index('generated_keys=('):up.index(')', up.index('generated_keys=('))])

    def test_agents_config_gives_each_agent_its_own_hook_token(self):
        import hashlib
        import hmac
        with tempfile.TemporaryDirectory() as tmp:
            env = Path(tmp) / '.env'
            env.write_text(f'USER_NAME=dev\nAGENT_COUNT=2\nLOCAL_AGENT_COUNT=1\nLOCAL_REPOS_DIR={tmp}\nMCP_GATEWAY_KEY={"g" * 64}\n')
            for _ in range(2):
                subprocess.run(['python3', str(ROOT / 'scripts/agents-config.py'), str(env)], check=True, capture_output=True)
            text = env.read_text()
            secrets_ = re.findall(r'(?m)^BROKER_HOOK_SECRET=([0-9a-f]{64})$', text)
            self.assertEqual(len(secrets_), 1)  # written once, kept
            agents = (Path(tmp) / 'compose.agents.yaml')
            self.assertEqual(agents.stat().st_mode & 0o777, 0o600)  # it holds the tokens
            tokens = dict(re.findall(r'(?m)^  (claude-[\w-]+):\n(?:    .*\n)*?      BROKER_HOOK_TOKEN: (\S+)$', agents.read_text()))
            self.assertEqual(sorted(tokens), ['claude-1', 'claude-2', 'claude-local-1'])
            for agent, token in tokens.items():
                # The broker's derivation (broker/hookauth.go): the name and its HMAC; neither key is in it.
                mac = hmac.new(secrets_[0].encode(), ('marathon-hook:' + agent).encode(), hashlib.sha256).hexdigest()
                self.assertEqual(token, f'{agent}.{mac}')
                self.assertNotIn(secrets_[0], token)
                self.assertNotIn('g' * 64, token)

    def test_agents_config_moves_unchanged_browser_mcps_to_the_broker(self):
        with tempfile.TemporaryDirectory() as tmp:
            (Path(tmp) / 'config').mkdir()
            lst = Path(tmp) / 'config' / 'mcp-servers.json'
            lst.write_text(json.dumps({'servers': [
                {'name': 'playwright', 'enabled': True, 'config': {'type': 'http', 'url': 'http://playwright-mcp:8931/mcp'}},
                {'name': 'chrome-devtools', 'enabled': False, 'config': {'type': 'http', 'url': 'http://chrome-devtools-mcp:8000/mcp',
                                                                          'headers': {'X-Mine': '1'}}},
                {'name': 'gitlab', 'enabled': True, 'config': {'type': 'http', 'url': 'http://gitlab-mcp:8000/mcp'}}]}))
            env = Path(tmp) / '.env'
            env.write_text(f'USER_NAME=dev\nAGENT_COUNT=1\nLOCAL_AGENT_COUNT=0\n')
            out = subprocess.run(['python3', str(ROOT / 'scripts/agents-config.py'), str(env)], capture_output=True, text=True, check=True)
            self.assertIn('Moved playwright in config/mcp-servers.json', out.stdout)
            servers = {s['name']: s for s in json.loads(lst.read_text())['servers']}
            self.assertEqual(servers['playwright']['config']['url'], 'http://session-broker:8790/browser/playwright/mcp')
            self.assertTrue(servers['playwright']['enabled'])
            # Changed by the user: left alone.
            self.assertEqual(servers['chrome-devtools']['config']['url'], 'http://chrome-devtools-mcp:8000/mcp')
            self.assertEqual(servers['gitlab']['config']['url'], 'http://gitlab-mcp:8000/mcp')
            self.assertEqual(servers['playwright']['config']['headers'], {'Authorization': 'Bearer ${BROKER_HOOK_TOKEN}'})
            again = subprocess.run(['python3', str(ROOT / 'scripts/agents-config.py'), str(env)], capture_output=True, text=True, check=True)
            self.assertNotIn('Moved', again.stdout)

    def test_only_the_broker_holds_the_hook_secret(self):
        # Read as text (PyYAML may be missing): the secret is named once, in
        # session-broker's environment, and no service gets the old shared hook token.
        text = (ROOT / 'compose.yaml').read_text()
        uses = [m.start() for m in re.finditer(r'(?m)^\s+BROKER_HOOK_SECRET:', text)]
        self.assertEqual(len(uses), 1)
        self.assertGreater(uses[0], text.index('\n  session-broker:'))
        self.assertLess(uses[0], text.index('\n  phei:'))
        self.assertNotRegex(text, r'(?m)^\s+BROKER_HOOK_TOKEN:')

    def test_agents_config_gives_broker_entries_the_hook_token(self):
        # The broker no longer takes the gateway key: an install's entries for it
        # that send the key get the agent's hook token, whatever else they say.
        with tempfile.TemporaryDirectory() as tmp:
            (Path(tmp) / 'config').mkdir()
            lst = Path(tmp) / 'config' / 'mcp-servers.json'
            gw = {'Authorization': 'Bearer ${MCP_GATEWAY_KEY}'}
            lst.write_text(json.dumps({'servers': [
                {'name': 'playwright', 'enabled': True, 'config': {'type': 'http', 'url': 'http://session-broker:8790/browser/playwright/mcp',
                                                                    'headers': dict(gw, **{'X-Mine': '1'}), 'headersHelper': 'exec phei mcp-headers'}},
                {'name': 'qemu', 'enabled': True, 'config': {'type': 'http', 'url': 'http://qemu-mcp:8000/mcp', 'headers': dict(gw)}}]}))
            env = Path(tmp) / '.env'
            env.write_text('USER_NAME=dev\nAGENT_COUNT=1\nLOCAL_AGENT_COUNT=0\n')
            subprocess.run(['python3', str(ROOT / 'scripts/agents-config.py'), str(env)], capture_output=True, text=True, check=True)
            servers = {s['name']: s for s in json.loads(lst.read_text())['servers']}
            self.assertEqual(servers['playwright']['config']['headers'], {'Authorization': 'Bearer ${BROKER_HOOK_TOKEN}', 'X-Mine': '1'})
            self.assertEqual(servers['qemu']['config']['headers'], gw)  # a bridge: still the gateway key

    def test_agents_config_local_access(self):
        with tempfile.TemporaryDirectory() as tmp:
            env = Path(tmp) / '.env'
            (Path(tmp) / 'agent-mounts.yaml').write_text('- /srv/data:/data\n')
            run = lambda: subprocess.run(['python3', str(ROOT / 'scripts/agents-config.py'), str(env)], capture_output=True, text=True)
            env.write_text(f'USER_NAME=dev\nAGENT_COUNT=1\nLOCAL_AGENT_COUNT=1\nLOCAL_REPOS_DIR={tmp}/local\n')
            self.assertEqual(run().returncode, 0)
            text = (Path(tmp) / 'compose.agents.yaml').read_text()
            local = text[text.index('claude-local-1:'):]
            self.assertIn('service: local-agent-base', local)
            self.assertNotIn('/srv/data', local)
            env.write_text(env.read_text() + 'LOCAL_AGENT_ACCESS=shared\n')
            out = run()
            self.assertEqual(out.returncode, 0, out.stderr)
            self.assertIn('with the shared folders', out.stdout)
            text = (Path(tmp) / 'compose.agents.yaml').read_text()
            local = text[text.index('claude-local-1:'):]
            self.assertIn('service: local-agent-shared-base', local)
            self.assertIn('/srv/data', local)  # agent-mounts.yaml too
            env.write_text(env.read_text() + 'LOCAL_AGENT_ACCESS=open\n')
            out = run()
            self.assertNotEqual(out.returncode, 0)
            self.assertIn('isolated or shared', out.stderr)

    def test_agents_config_fills_the_empty_line_of_env_example(self):
        """.env.example ships LLM_TOKEN_LOCAL_1= empty: the token goes into that line, not a second one."""
        with tempfile.TemporaryDirectory() as tmp:
            env = Path(tmp) / '.env'
            env.write_text(f'USER_NAME=dev\nLLM_TOKEN_LOCAL_1=\nLOCAL_REPOS_DIR={tmp}/local\n')
            for _ in range(2):
                subprocess.run(['python3', str(ROOT / 'scripts/agents-config.py'), str(env)], check=True, capture_output=True)
            lines = env.read_text().splitlines()
            self.assertEqual(len([l for l in lines if l.startswith('LLM_TOKEN_LOCAL_1=')]), 1)
            self.assertRegex(lines[1], r'^LLM_TOKEN_LOCAL_1=llm_\S{20,}$')

    def test_phei_config_has_a_token_for_the_local_agent(self):
        import hashlib
        with tempfile.TemporaryDirectory() as tmp:
            env, out = Path(tmp) / '.env', Path(tmp) / 'phei/phei.yaml'
            env.write_text('USER_NAME=dev\n')
            subprocess.run(['python3', str(ROOT / 'scripts/phei-config.py'), str(env), str(out)], check=True, capture_output=True)
            token = re.search(r'(?m)^PHEI_TOKEN_LOCAL_1=(\S+)$', env.read_text()).group(1)
            self.assertIn(hashlib.sha256(token.encode()).hexdigest(), out.read_text().split('admin_sha256')[0])

    def test_phei_public_url_comes_from_env(self):
        """Browsers reach phei where public_url says (answer links, Web Push); the
        default is the stack-internal address."""
        with tempfile.TemporaryDirectory() as tmp:
            env, out = Path(tmp) / '.env', Path(tmp) / 'phei/phei.yaml'
            env.write_text('USER_NAME=dev\n')
            run = ['python3', str(ROOT / 'scripts/phei-config.py'), str(env), str(out)]
            subprocess.run(run, check=True, capture_output=True)
            self.assertIn('\npublic_url: http://phei:7777\n', out.read_text())
            with env.open('a') as f:
                f.write('PHEI_PUBLIC_URL=http://localhost:7777\n')
            subprocess.run(run, check=True, capture_output=True)
            self.assertIn('\npublic_url: http://localhost:7777\n', out.read_text())


class LocalAgentTeamTests(unittest.TestCase):
    """A team leader learns that local agents are trusted and where their boundary is."""

    def test_managed_claude_md_explains_local_agents(self):
        text = (ROOT / 'agents/managed-CLAUDE.md').read_text()
        for phrase in ('claude-local-', 'trusted', 'only the session-broker and phei', '~/src/local',
                       'team_spawn', 'summaries, numbers or yes/no'):
            self.assertIn(phrase, text)


class ComposeFileTests(unittest.TestCase):
    """docker compose refuses a mapping key defined twice; PyYAML would not notice."""

    def assert_no_duplicate_keys(self, path):
        try:
            import yaml
        except ImportError:
            self.skipTest('PyYAML not installed')

        class Strict(yaml.SafeLoader):
            pass

        def mapping(loader, node):
            keys = [k.value for k, _ in node.value if k.tag != 'tag:yaml.org,2002:merge']
            dup = sorted({k for k in keys if keys.count(k) > 1})
            self.assertEqual(dup, [], '%s: defined twice at line %d' % (path.name, node.start_mark.line + 1))
            loader.flatten_mapping(node)
            return loader.construct_mapping(node)

        Strict.add_constructor(yaml.resolver.BaseResolver.DEFAULT_MAPPING_TAG, mapping)
        yaml.load(path.read_text(), Loader=Strict)

    def test_compose_has_no_duplicate_keys(self):
        self.assert_no_duplicate_keys(ROOT / 'compose.yaml')


class DockerSwitchTests(unittest.TestCase):
    """DOCKER_FOR_AGENTS=on adds dind and docker-gate (compose.docker.yaml) and
    points every claude-N at the gate; off, none of it exists."""

    ON = 'USER_NAME=dev\nAGENT_COUNT=2\nLOCAL_AGENT_COUNT=1\nDOCKER_FOR_AGENTS=on\n'
    REPOS = '${REPOS_TARGET:-/home/${USER_NAME:-developer}/src/repos}'

    def setUp(self):
        try:
            import yaml  # noqa: F401
        except ImportError:
            self.skipTest('PyYAML not installed')
        spec = importlib.util.spec_from_file_location('agents_config', ROOT / 'scripts/agents-config.py')
        self.mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(self.mod)

    def configure(self, tmp, env_text=None, runs=1):
        """Runs agents-config.py on tmp/.env (written first when env_text is
        given); returns (compose.agents.yaml text, .env text)."""
        env = Path(tmp) / '.env'
        if env_text is not None:
            env.write_text(env_text + f'LOCAL_REPOS_DIR={tmp}/local\n')
        for _ in range(runs):
            subprocess.run(['python3', str(ROOT / 'scripts/agents-config.py'), str(env)], check=True, capture_output=True)
        return (Path(tmp) / 'compose.agents.yaml').read_text(), env.read_text()

    def test_unknown_switch_value_warns(self):
        # Anything but on is off; a typo such as "yes" or "true" must not go
        # unnoticed.
        for value, warns in (('yes', True), ('ON ', False), ('off', False), ('', False), ('true', True)):
            with tempfile.TemporaryDirectory() as tmp:
                env = Path(tmp) / '.env'
                env.write_text(f'USER_NAME=dev\nDOCKER_FOR_AGENTS={value}\nLOCAL_REPOS_DIR={tmp}/local\n')
                r = subprocess.run(['python3', str(ROOT / 'scripts/agents-config.py'), str(env)],
                                   capture_output=True, text=True, check=True)
                self.assertEqual('DOCKER_FOR_AGENTS' in r.stderr, warns, f'{value!r}: {r.stderr}')

    @staticmethod
    def compose_file(env_text):
        return re.findall(r'(?m)^COMPOSE_FILE=(.*)$', env_text)[-1]

    def resolve(self, text):
        return self.mod.expand(text, {'USER_NAME': 'dev'})

    def test_off_changes_nothing(self):
        out = []
        for extra in ('', 'DOCKER_FOR_AGENTS=off\n'):
            with tempfile.TemporaryDirectory() as tmp:
                # The same hook secret in both, or each run makes its own.
                out.append(self.configure(tmp, 'USER_NAME=dev\nAGENT_COUNT=2\nBROKER_HOOK_SECRET=' + '0' * 64 + '\n' + extra))
        (text_a, env_a), (text_b, env_b) = out
        self.assertEqual(text_a, text_b)
        self.assertEqual(self.compose_file(env_a), self.compose_file(env_b))
        self.assertNotIn('docker', text_a.lower())
        self.assertNotIn('docker', self.compose_file(env_a).lower())
        self.assertNotIn('DOCKER_GATE_TOKEN', env_b)
        self.assertNotIn('dind', generated_stack('USER_NAME=dev\nDOCKER_FOR_AGENTS=off\n')[0]['services'])

    def test_on_adds_file_token_and_agent_settings(self):
        with tempfile.TemporaryDirectory() as tmp:
            _, env = self.configure(tmp, self.ON)
            self.assertTrue(self.compose_file(env).endswith(':compose.docker.yaml'), self.compose_file(env))
            tokens = re.findall(r'(?m)^DOCKER_GATE_TOKEN=(.*)$', env)
            self.assertEqual(len(tokens), 1)
            self.assertRegex(tokens[0], r'^[0-9a-f]{64}$')
            _, again = self.configure(tmp, runs=1)
            self.assertEqual(re.findall(r'(?m)^DOCKER_GATE_TOKEN=(.*)$', again), tokens)
        services = generated_stack(self.ON)[0]['services']
        for name in ('claude-1', 'claude-2'):
            svc = services[name]
            self.assertEqual(sorted(svc['networks']), ['docker-net', 'mcp-net'], name)
            self.assertEqual(svc['environment']['DOCKER_HOST'], 'tcp://docker-gate:2375', name)
            self.assertEqual(svc['environment']['TESTCONTAINERS_HOST_OVERRIDE'], 'dind', name)
            self.assertEqual(svc['environment']['TESTCONTAINERS_RYUK_DISABLED'], 'true', name)
            self.assertEqual(svc['environment']['BASH_DEFAULT_TIMEOUT_MS'], '120000', name)
            self.assertEqual(svc['environment']['BASH_MAX_TIMEOUT_MS'], '900000', name)
        local = services['claude-local-1']
        self.assertNotIn('DOCKER_HOST', local['environment'])
        self.assertNotIn('docker-net', local['networks'])

    def test_empty_token_line_is_filled(self):
        with tempfile.TemporaryDirectory() as tmp:
            _, env = self.configure(tmp, 'USER_NAME=dev\nDOCKER_GATE_TOKEN=\nDOCKER_FOR_AGENTS=on\n')
            self.assertRegex(env.splitlines()[1], r'^DOCKER_GATE_TOKEN=[0-9a-f]{64}$')

    def test_switching_off_removes_the_file(self):
        with tempfile.TemporaryDirectory() as tmp:
            self.configure(tmp, self.ON)
            env = Path(tmp) / '.env'
            env.write_text(env.read_text().replace('DOCKER_FOR_AGENTS=on', 'DOCKER_FOR_AGENTS=off'))
            text, env_text = self.configure(tmp)
        self.assertEqual(self.compose_file(env_text), 'compose.yaml:compose.agents.yaml')
        self.assertNotIn('docker', text.lower())

    def mounted_stack(self, env_text=None):
        with tempfile.TemporaryDirectory() as tmp:
            Path(tmp, 'repos').mkdir()
            mounts = f'- type: bind\n  source: {tmp}/repos\n  target: /home/dev/src/github.com\n'
            return generated_stack(env_text or self.ON, mounts)[0], f'{tmp}/repos'

    def test_bind_roots_follow_agent_mounts(self):
        services = self.mounted_stack()[0]['services']
        roots = services['docker-gate']['environment']['DOCKER_BIND_ROOTS']
        self.assertEqual(roots, self.REPOS + ':/home/dev/src/github.com')
        self.assertIn('/home/dev/src/github.com', [m['target'] for m in services['dind']['volumes'] if isinstance(m, dict)])

    def test_agents_get_the_bind_roots(self):
        # The docker wrapper lets the CLI write local files only inside these
        # roots; it reads them from the agent's own (PID 1) environment.
        for services in (self.mounted_stack()[0]['services'], generated_stack(self.ON)[0]['services']):
            roots = services['docker-gate']['environment']['DOCKER_BIND_ROOTS']
            for name in ('claude-1', 'claude-2'):
                self.assertEqual(services[name]['environment']['DOCKER_BIND_ROOTS'], roots, name)
            self.assertNotIn('DOCKER_BIND_ROOTS', services['claude-local-1']['environment'])
        off = generated_stack('USER_NAME=dev\nAGENT_COUNT=1\n')[0]['services']
        self.assertNotIn('DOCKER_BIND_ROOTS', off['claude-1']['environment'])

    def test_roots_are_quoted(self):
        # A folder name with " #" or ": " must reach the gate, the agents and
        # qemu-mcp whole, not cut off as a YAML comment or read as a mapping.
        with tempfile.TemporaryDirectory() as tmp:
            Path(tmp, 'repos').mkdir()
            target = '/home/dev/src/my #repos: x'
            mounts = f'- type: bind\n  source: {tmp}/repos\n  target: "{target}"\n'
            services = generated_stack(self.ON, mounts)[0]['services']
        want = self.REPOS + ':' + target
        self.assertEqual(services['docker-gate']['environment']['DOCKER_BIND_ROOTS'], want)
        self.assertEqual(services['claude-1']['environment']['DOCKER_BIND_ROOTS'], want)
        self.assertEqual(services['qemu-mcp']['environment']['QEMU_ROOTS'], want)

    def test_gate_sees_the_roots_read_only(self):
        services = self.mounted_stack()[0]['services']
        roots = self.resolve(services['docker-gate']['environment']['DOCKER_BIND_ROOTS']).split(':')
        self.assertEqual(roots, ['/home/dev/src/repos', '/home/dev/src/github.com'])

        def binds(name):
            return {self.resolve(m['target']): m for m in services[name]['volumes']
                    if isinstance(m, dict) and m.get('type') == 'bind'}
        gate, dind = binds('docker-gate'), binds('dind')
        for root in roots:
            self.assertIn(root, gate, root)
            self.assertIs(gate[root].get('read_only'), True, root)
            self.assertIn(root, dind, root)
            self.assertFalse(dind[root].get('read_only'), root)
            self.assertEqual(gate[root]['source'], dind[root]['source'], root)

    def test_registry_mirror(self):
        dind = generated_stack(self.ON + 'DOCKER_REGISTRY=mirror.example:5000\n')[0]['services']['dind']
        self.assertIn('--registry-mirror=https://mirror.example:5000', dind['command'])
        # The mirror comes on top of dind's own flags, not instead of them.
        args = ' '.join(dind['entrypoint'] + dind['command'])
        self.assertIn('--host="tcp://$$api_ip:2376"', args)
        dind = generated_stack(self.ON + 'DOCKER_REGISTRY=docker.io\n')[0]['services']['dind']
        self.assertNotIn('command', dind)

    def test_dind_listens_on_tcp_with_tls_only(self):
        dind = generated_stack(self.ON + 'DOCKER_REGISTRY=mirror.example:5000\n')[0]['services']['dind']
        args = ' '.join(dind['entrypoint'] + dind.get('command', []))
        # Only on its address on dind-api, which no agent shares.
        self.assertIn('--host="tcp://$$api_ip:2376"', args)
        self.assertIn('getent hosts dind-api', args)
        self.assertNotIn('0.0.0.0', args)
        self.assertIn('--tlsverify', args)
        self.assertNotIn('unix://', args)
        # "dockerd" first: dockerd-entrypoint.sh's defaults would add a unix socket.
        self.assertRegex(args, r'exec dockerd-entrypoint\.sh dockerd ')
        # Empty, so that the image's entrypoint makes no certificates in dind.
        self.assertEqual(dind['environment']['DOCKER_TLS_CERTDIR'], '')
        self.assertNotIn('_tls_generate_certs', args)

    def test_dind_certificate_covers_the_name_the_gate_dials(self):
        services = generated_stack(self.ON)[0]['services']
        self.assertEqual(services['dind']['hostname'], 'dind')
        self.assertIn('DNS:dind-api', services['dind-certs']['environment']['DOCKER_TLS_SAN'])
        self.assertEqual(services['dind']['networks']['dind-api']['aliases'], ['dind-api'])
        self.assertEqual(services['docker-gate']['environment']['DIND_URL'], 'https://dind-api:2376')

    def test_client_key_never_in_dind(self):
        # A bind source raced into a symlink mounts whatever dind's filesystem
        # holds: the client key and the CA key must not be there, and only the
        # gate shares the network dind's API listens on.
        compose = self.mounted_stack()[0]
        services = compose['services']

        def volume_sources(svc):
            out = set()
            for m in svc.get('volumes') or []:
                out.add(m.get('source') if isinstance(m, dict) else m.split(':', 1)[0])
            return out
        mounting = {key: sorted(n for n, svc in services.items() if key in volume_sources(svc))
                    for key in ('dind_ca', 'dind_server_certs', 'docker_gate_certs')}
        self.assertEqual(mounting, {'dind_ca': ['dind-certs'], 'dind_server_certs': ['dind', 'dind-certs'],
                                    'docker_gate_certs': ['dind-certs', 'docker-gate']})
        server = [m for m in services['dind']['volumes'] if isinstance(m, dict) and m.get('source') == 'dind_server_certs']
        self.assertEqual((server[0]['target'], server[0]['read_only']), ('/certs/server', True))
        self.assertEqual(services['dind']['depends_on']['dind-certs']['condition'], 'service_completed_successfully')
        self.assertEqual(services['dind-certs']['network_mode'], 'none')
        self.assertFalse(services['dind-certs'].get('privileged'))
        on_api = sorted(n for n, svc in services.items() if 'dind-api' in (svc.get('networks') or []))
        self.assertEqual(on_api, ['dind', 'docker-gate'])
        self.assertIs(compose['networks']['dind-api']['internal'], True)
        # The healthcheck needs no client key either.
        self.assertNotIn('/certs/client', json.dumps(services['dind']))

    def test_dind_and_gate(self):
        compose = generated_stack(self.ON)[0]
        dind, gate = compose['services']['dind'], compose['services']['docker-gate']
        self.assertRegex(dind['image'], r'^\$\{DIND_REGISTRY:-\$\{DOCKER_REGISTRY:-docker\.io\}\}/docker:28-dind@sha256:[0-9a-f]{64}$')
        self.assertEqual(compose['services']['dind-certs']['image'], dind['image'])
        self.assertIn('dind_data:/var/lib/docker', dind['volumes'])
        self.assertEqual(sorted(dind['networks']), ['dind-api', 'dind-egress', 'docker-net'])
        self.assertIs(compose['networks']['docker-net']['internal'], True)
        self.assertNotIn('internal', compose['networks']['dind-egress'] or {})
        self.assertEqual(gate['image'], 'local/docker-gate:latest')
        self.assertEqual(gate['build']['dockerfile'], 'docker-gate/Dockerfile')
        self.assertIs(gate['read_only'], True)
        self.assertIn('no-new-privileges:true', gate['security_opt'])
        self.assertEqual(sorted(gate['networks']), ['dind-api', 'docker-net', 'mcp-net'])
        self.assertEqual(sorted(gate['depends_on']), ['dind', 'session-broker'])
        env = gate['environment']
        self.assertEqual(env['DOCKER_GATE_USER'], '${HOST_UID:-1000}:${HOST_GID:-1000}')
        self.assertTrue(env['DOCKER_GATE_TOKEN'].startswith('${DOCKER_GATE_TOKEN:?'))
        self.assertEqual(env['BROKER_URL'], 'http://session-broker:8790')
        self.assertEqual(env['DOCKER_CERT_PATH'], '/certs/client')
        self.assertEqual(env['DOCKER_GATE_WAIT'], '${DOCKER_GATE_WAIT:-600}')
        certs = [m for m in gate['volumes'] if isinstance(m, dict) and m.get('source') == 'docker_gate_certs']
        self.assertEqual(len(certs), 1)
        self.assertEqual((certs[0]['target'], certs[0]['read_only']), ('/certs/client', True))
        self.assertNotIn('dind_certs', compose['volumes'])
        for v in ('dind_data', 'dind_ca', 'dind_server_certs', 'docker_gate_certs'):
            self.assertIn(v, compose['volumes'])

    def test_docker_compose_never_mounts_the_socket(self):
        compose = self.mounted_stack()[0]
        for name, svc in compose['services'].items():
            for m in svc.get('volumes') or []:
                self.assertNotIn('docker.sock', json.dumps(m), name)
        with tempfile.TemporaryDirectory() as tmp:
            text, _ = self.configure(tmp, self.ON)
        for source in (text, (ROOT / 'compose.docker.yaml').read_text(), (ROOT / 'compose.yaml').read_text()):
            self.assertNotIn('docker.sock', source)
        privileged = sorted(n for n, s in compose['services'].items() if s.get('privileged'))
        self.assertEqual(privileged, ['dind'])

    def test_compose_docker_has_no_duplicate_keys(self):
        ComposeFileTests('assert_no_duplicate_keys').assert_no_duplicate_keys(ROOT / 'compose.docker.yaml')

    def test_env_example_documents_the_switch(self):
        text = (ROOT / '.env.example').read_text()
        self.assertRegex(text, r'(?m)^DOCKER_FOR_AGENTS=off$')
        self.assertRegex(text, r'(?m)^DOCKER_GATE_WAIT=600$')
        self.assertLess(text.index('AGENT_COUNT='), text.index('DOCKER_FOR_AGENTS='))


class EnvFileTests(unittest.TestCase):
    """setup.sh reads .env as Compose does, never as shell code: .env holds secrets
    and Compose-style lines (unquoted spaces) that bash would run or split."""

    def read(self, content, **env):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / '.env'
            path.write_text(content)
            marker = Path(tmp) / 'ran'
            script = f'source scripts/common.sh && export_env_file {path} && env -0'
            base = {k: v for k, v in os.environ.items() if not k.startswith('T_')}
            out = subprocess.run(['bash', '-c', script], cwd=ROOT, check=True, capture_output=True,
                                 env={**base, 'HOME': '/home/dev', 'MARK': str(marker), **env}).stdout
            self.assertFalse(marker.exists(), 'a value was run as a command')
        pairs = (item.split(b'=', 1) for item in out.split(b'\0') if b'=' in item)
        return {k.decode(): v.decode() for k, v in pairs if k.startswith(b'T_')}

    def test_values_are_read_as_compose_reads_them(self):
        got = self.read(
            '# comment\n'
            '\n'
            'T_PLAIN=abc\n'
            'T_SPACES=openid email profile\n'
            'T_COMMENT=value # trailing comment\n'
            'T_DQ="quoted # not a comment"\n'
            "T_SQ='${HOME} stays literal'\n"
            'T_HOME=${HOME}/src\n'
            'T_BARE=$HOME/go\n'
            'T_CMD=$(touch "$MARK")`touch "$MARK"`\n'
            'T_CRLF=dos\r\n'
            'T_EMPTY=\n'
        )
        self.assertEqual(got, {
            'T_PLAIN': 'abc',
            'T_SPACES': 'openid email profile',
            'T_COMMENT': 'value',
            'T_DQ': 'quoted # not a comment',
            'T_SQ': '${HOME} stays literal',
            'T_HOME': '/home/dev/src',
            'T_BARE': '/home/dev/go',
            'T_CMD': '$(touch "$MARK")`touch "$MARK"`',
            'T_CRLF': 'dos',
            'T_EMPTY': '',
        })

    def test_environment_wins_over_env_file(self):
        # As in Compose: a variable set in the shell overrides .env.
        self.assertEqual(self.read('T_X=file\n', T_X='shell'), {'T_X': 'shell'})

    def test_empty_file_exports_nothing(self):
        self.assertEqual(self.read(''), {})

    def test_setup_reads_env_without_sourcing_it(self):
        text = (ROOT / 'scripts/setup.sh').read_text()
        self.assertIn('export_env_file', text)
        self.assertNotRegex(text, r'(?m)^\s*(\.|source)\s+\S*\.env\b')

    def test_up_checks_paths_as_compose_resolves_them(self):
        # SHARED_REPOS_DIR=/home/${USER_NAME}/src: USER_NAME is set in .env, not
        # in the shell, so up.sh's checks need .env's values exported first.
        with tempfile.TemporaryDirectory() as tmp:
            repos = Path(tmp) / 'home' / 'dev' / 'src'
            repos.mkdir(parents=True)
            (Path(tmp) / '.env').write_text(f'USER_NAME=dev\nSHARED_REPOS_DIR={tmp}/home/${{USER_NAME}}/src\n')
            script = (ROOT / 'scripts/up.sh').read_text()
            head = script[:script.index('# Both host-side bind mounts')]
            head = head.replace('cd "$(dirname "$0")/.."', f'cd {tmp}').replace('source scripts/common.sh', f'source {ROOT}/scripts/common.sh')
            env = {k: v for k, v in os.environ.items() if k not in ('USER_NAME', 'SHARED_REPOS_DIR')}
            run = subprocess.run(['bash', '-c', head], capture_output=True, text=True, env=env)
            self.assertEqual(run.returncode, 0, run.stderr)


class SessionStepTests(unittest.TestCase):
    """The web UI shows each session's current step from Claude's to-do list, so the
    agents get the to-do tools (hidden from current models by default) and are told
    to keep a list at the right grain."""

    def test_agent_env_enables_todo_tools(self):
        try:
            import yaml
        except ImportError:
            self.skipTest('PyYAML not installed')
        compose = yaml.safe_load((ROOT / 'compose.yaml').read_text())
        self.assertEqual(compose['x-agent-env']['CLAUDE_CODE_ENABLE_TODO_TOOLS'], '1')

    def test_managed_claude_md_asks_for_a_todo_list(self):
        text = (ROOT / 'agents/managed-CLAUDE.md').read_text()
        for phrase in ('to-do list', 'takes minutes', 'current step'):
            self.assertIn(phrase, text)


class TmuxClipboardTests(unittest.TestCase):
    """Copies inside the agents' tmux reach the attached terminal (the web UI's
    xterm.js copies OSC 52 to the browser clipboard). Claude Code copies with
    `tmux load-buffer -w -` from inside its pane, which tmux 3.3 does not send on."""

    def test_claude_code_copy_reaches_the_attached_terminal(self):
        import shutil
        import time
        if not (shutil.which('tmux') and shutil.which('script')):
            self.skipTest('tmux and script(1) needed')
        with tempfile.TemporaryDirectory() as tmp:
            tmp = Path(tmp)
            bindir = tmp / 'bin'
            bindir.mkdir()
            (bindir / 'stack-osc52').symlink_to(ROOT / 'agents/osc52.sh')
            (bindir / 'claude-identity').write_text('#!/bin/sh\necho test\n')
            (bindir / 'claude-identity').chmod(0o755)
            env = dict(os.environ, PATH=f'{bindir}:{os.environ["PATH"]}', TERM='xterm-256color')
            env.pop('TMUX', None)
            # A short socket path: unix sockets have a ~100 byte limit, temp dirs can be longer.
            sock = f'/tmp/stack-osc-{os.getpid()}'
            tmux = ['tmux', '-S', sock, '-f', str(ROOT / 'agents/tmux.conf')]
            log = tmp / 'terminal.log'
            subprocess.run(tmux + ['new-session', '-d', '-s', 't', '-x', '100', '-y', '30',
                                   'sh -c "while :; do read -r l && eval \\"\\$l\\"; done"'], env=env, check=True)
            client = subprocess.Popen(['script', '-qfc', f'tmux -S {sock} attach -t t', str(log)], env=env,
                                      stdin=subprocess.PIPE, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            try:
                time.sleep(1.5)
                subprocess.run(tmux + ['send-keys', '-t', 't', 'printf copied | tmux load-buffer -w -', 'Enter'], env=env, check=True)
                deadline = time.time() + 5
                while time.time() < deadline and b']52;c;Y29waWVk' not in log.read_bytes():
                    time.sleep(0.2)
                self.assertIn(b']52;c;Y29waWVk', log.read_bytes())
            finally:
                subprocess.run(tmux + ['kill-server'], env=env)
                client.kill()


class ToolchainPathTests(unittest.TestCase):
    """Login shells source /etc/profile, which hard-resets PATH and throws away
    the image's ENV PATH. tmux panes run $SHELL -l, so the Go toolchain must be
    restored from /etc/profile.d, not only from the Dockerfile ENV."""

    PROFILE = ROOT / 'agents/profile.sh'

    def test_profile_script_is_installed_into_profile_d(self):
        dockerfile = (ROOT / 'agents/Dockerfile').read_text()
        self.assertIn('COPY agents/profile.sh /etc/profile.d/', dockerfile)

    def test_env_path_covers_non_login_shells(self):
        dockerfile = (ROOT / 'agents/Dockerfile').read_text()
        path_line = next(l for l in dockerfile.splitlines() if l.strip().startswith('PATH='))
        self.assertIn('/opt/host-go/bin', path_line)
        self.assertIn('/go/bin', path_line)

    def test_profile_prepends_toolchain_without_duplicating(self):
        script = self.PROFILE.read_text()
        probe = f'HOME=/home/dev GOPATH=/home/dev/go; . {self.PROFILE}; . {self.PROFILE}; echo "$PATH"'
        out = subprocess.run(['bash', '-c', probe], capture_output=True, text=True, check=True).stdout.strip()
        entries = out.split(':')
        self.assertIn('/opt/host-go/bin', entries)
        self.assertIn('/home/dev/go/bin', entries)
        # Sourcing twice (nested login shells) must not grow PATH.
        self.assertEqual(entries.count('/opt/host-go/bin'), 1)
        self.assertEqual(entries.count('/home/dev/go/bin'), 1)
        self.assertIn('export GOROOT=/opt/host-go', script)

    def test_usr_local_bin_comes_first(self):
        # /usr/local/bin/docker is the wrapper Bash(docker:*) is meant for; a
        # docker in a folder the agent can write (~/go/bin) must not shadow it.
        dockerfile = (ROOT / 'agents/Dockerfile').read_text()
        path_line = next(l for l in dockerfile.splitlines() if l.strip().startswith('PATH='))
        self.assertTrue(path_line.strip().startswith('PATH="/usr/local/bin:'), path_line)
        for start in ('/usr/local/bin:/usr/bin:/bin', '/home/dev/go/bin:/usr/bin:/usr/local/bin:/bin', '/usr/bin:/bin'):
            probe = f'PATH={start}; HOME=/home/dev GOPATH=/home/dev/go; . {self.PROFILE}; . {self.PROFILE}; echo "$PATH"'
            entries = subprocess.run(['sh', '-c', probe], capture_output=True, text=True, check=True).stdout.strip().split(':')
            self.assertEqual(entries[0], '/usr/local/bin', entries)
            self.assertEqual(entries.count('/usr/local/bin'), 1, entries)
            self.assertIn('/home/dev/go/bin', entries)
            self.assertIn('/usr/bin', entries)

    def test_entrypoint_does_not_duplicate_path_setup(self):
        entrypoint = (ROOT / 'agents/agent-entrypoint.sh').read_text()
        # The .bashrc block is append-once-guarded, so PATH must not live there:
        # existing homes would never receive later edits.
        self.assertNotIn('export PATH="/opt/host-go/bin', entrypoint)


class CgoToolchainTests(unittest.TestCase):
    """The host Go SDK is bind-mounted without a C compiler, so cgo builds
    (gopacket/libpcap, go-sqlite3, -race) depend on image-provided packages."""

    def test_image_installs_cgo_and_pcap_packages(self):
        dockerfile = (ROOT / 'agents/Dockerfile').read_text()
        apt = dockerfile.split('apt-get install')[1].split('rm -rf')[0]
        for package in ('gcc', 'libc6-dev', 'libpcap-dev', 'pkg-config', 'make'):
            self.assertRegex(apt, rf'(?m)^\s*{re.escape(package)} \\\\?$',
                             f'{package} missing from the apt install list')

    def test_cgo_is_enabled_in_env(self):
        dockerfile = (ROOT / 'agents/Dockerfile').read_text()
        self.assertIn('CGO_ENABLED=1', dockerfile)


class DevToolingTests(unittest.TestCase):
    """helm, golangci-lint and Chrome are downloaded at build time, so each must
    stay pinned and checksum- or signature-verified."""

    def test_cli_tools_are_pinned_and_verified(self):
        dockerfile = (ROOT / 'agents/Dockerfile').read_text()
        for arg in ('HELM_VERSION', 'GOLANGCI_LINT_VERSION', 'CHROME_DEVTOOLS_MCP_VERSION'):
            self.assertRegex(dockerfile, rf'(?m)^ARG {arg}=\S+$', f'{arg} not pinned')
        self.assertIn('sha256sum -c "$tarball.sha256sum"', dockerfile)
        self.assertIn('-checksums.txt', dockerfile)
        self.assertIn('signed-by=/etc/apt/keyrings/google-chrome.asc', dockerfile)
        self.assertIn('chrome-devtools-mcp@${CHROME_DEVTOOLS_MCP_VERSION}', dockerfile)

    def test_chrome_devtools_sidecar_pins_the_agents_version(self):
        def pin(path):
            m = re.search(r'(?m)^ARG CHROME_DEVTOOLS_MCP_VERSION=(\S+)$', (ROOT / path).read_text())
            self.assertIsNotNone(m, path)
            return m.group(1)
        self.assertEqual(pin('chrome-devtools/Dockerfile'), pin('agents/Dockerfile'))
        self.assertIn('chrome-devtools-mcp@${CHROME_DEVTOOLS_MCP_VERSION}', (ROOT / 'chrome-devtools/Dockerfile').read_text())

    def test_github_cli_is_pinned_and_verified(self):
        dockerfile = (ROOT / 'agents/Dockerfile').read_text()
        self.assertRegex(dockerfile, r'(?m)^ARG GH_VERSION=\d+\.\d+\.\d+$')
        self.assertIn('gh_${GH_VERSION}_checksums.txt', dockerfile)
        self.assertIn('install -o root -g root -m 0755 "$name/bin/gh" /usr/local/bin/gh', dockerfile)

    def test_docker_cli_in_image(self):
        dockerfile = (ROOT / 'agents/Dockerfile').read_text()
        self.assertIn('https://download.docker.com/linux/debian', dockerfile)
        self.assertIn('signed-by=/etc/apt/keyrings/docker.asc', dockerfile)
        for pkg in ('docker-ce-cli', 'docker-buildx-plugin', 'docker-compose-plugin'):
            self.assertIn(pkg, dockerfile)
        block = dockerfile[dockerfile.index('download.docker.com'):]
        block = block.split('\n\n')[0]
        self.assertNotRegex(block, r'docker-ce(\s|\\|$)')
        self.assertNotIn('containerd', block)
        self.assertTrue(block.rstrip().endswith('docker --version'), block[-80:])

    def test_docker_allowed_in_claude_permissions(self):
        settings = json.loads((ROOT / 'agents/managed-settings.json').read_text())
        allow = settings['permissions']['allow']
        self.assertEqual(allow, ['mcp__marathon__report_turn', 'mcp__marathon__list_library_artifacts',
                                 'mcp__marathon__read_library_artifact',
                                 # Repository briefs (#111): only marathon's own brief store.
                                 'mcp__marathon__read_repo_brief', 'mcp__marathon__write_repo_brief',
                                 'Read(~/chat-uploads/**)', 'Bash(docker:*)',
                                 # A leader's team_spawn: phei asks the human first (spawn mode
                                 # ask) and limits the places, so auto mode's classifier need not.
                                 'mcp__phei__team_spawn'])
        # docker compose asks in Claude first (ask outranks allow), so the
        # user sees the whole command; the wrapper's compose check stays.
        self.assertEqual(settings['permissions']['ask'], ['Bash(docker compose:*)'])
        # context-mode stays at the image's pinned commit: no self-update.
        self.assertEqual(settings['permissions']['deny'], ['mcp__plugin_context-mode_context-mode__ctx_upgrade'])
        self.assertEqual(set(settings['permissions']), {'allow', 'ask', 'deny'})
        # A PreToolUse hook on Bash and context-mode's code tools makes every
        # command that mentions compose (or spells a docker subcommand oddly)
        # ask; the other entries stay.
        self.assertEqual(settings['hooks']['PreToolUse'], [
            {'matcher': 'AskUserQuestion', 'hooks': [{'type': 'command', 'command': 'stack-inbox-hook', 'timeout': 3600}]},
            {'matcher': '*', 'hooks': [{'type': 'command', 'command': 'exec phei hook', 'timeout': 10}]},
            {'matcher': '^(Bash|mcp__plugin_context-mode_context-mode__ctx_(execute|batch))$',
             'hooks': [{'type': 'command', 'command': 'stack-docker-ask-hook', 'timeout': 10}]}])
        self.assertEqual(settings['hooks']['PermissionRequest'],
                         [{'matcher': '*', 'hooks': [
                             {'type': 'command', 'command': 'stack-inbox-hook', 'timeout': 3600},
                             {'type': 'command', 'command': 'exec phei hook --wait 55m', 'timeout': 3600}]}])
        self.assertEqual(list(settings['hooks']),
                         ['SessionStart', 'UserPromptSubmit', 'PreToolUse', 'PermissionRequest',
                          'PostToolUse', 'Stop', 'StopFailure', 'PreCompact', 'SessionEnd'])

    def run_docker_hook(self, payload):
        data = payload if isinstance(payload, str) else json.dumps(payload)
        return subprocess.run(['python3', str(ROOT / 'agents/docker-ask-hook.py')], input=data,
                              capture_output=True, text=True, timeout=10)

    def test_docker_hook_asks_for_compose_and_odd_spellings(self):
        # Claude Code matches Bash(docker compose:*) literally: these spellings
        # would match Bash(docker:*) and run compose without a question.
        for command in (
            'docker compose up', 'docker  compose up', 'docker\tcompose up', 'docker "compose" up',
            "docker 'compose' up", 'docker comp""ose up', 'docker \\compose up', 'docker \\\ncompose up',
            'docker {compose,} up', 'docker ${HOME:+compose} up', 'docker $(echo compose) up',
            'C=compose; docker $C up', 'echo compose up | xargs docker', 'docker-compose up',
            "sh -c 'docker compose up'", 'env X=1 docker compose up', '/usr/bin/docker compose up',
            'DOCKER COMPOSE up', 'docker -D compose up', 'cd x && docker $SUB', 'docker `echo ps`',
            '/usr/bin/docker ps', '/bin/docker ps', 'X=1 docker "$c" up', 'docker \\ps',
            'ls | xargs docker', 'env -i docker $C', 'docker -l debug $C', 'true; docker\t ps',
            'echo x | xargs -I{} docker {} up', 'docker --log-level=debug "$C"',
            # docker in control-flow bodies and behind wrappers or redirects
            'if docker $(printf %s com)pose up; then :; fi', 'while docker $C up; do break; done',
            'until docker $C up; do :; done', 'if false; then :; elif docker $C up; then :; fi',
            'case x in x) docker $C up;; esac', 'timeout -s KILL 5 docker $C up', 'stdbuf -o L docker $C up',
            '>/dev/null docker $C up', 'coproc docker $C up', '2>&1 docker $C up', '! docker $C up',
            'xargs -a f docker', 'xargs --arg-file f -0 docker', 'parallel -j 2 docker ::: ps',
            # compose as a word next to compose file names and settings
            'docker compose -f compose.yaml up', 'docker-compose -f docker-compose.yml up',
            'COMPOSE_FILE=compose.yaml docker compose up', 'grep -n compose scripts/up.sh',
            'cat compose.yaml; docker compose up', 'Compose up',
            # heredocs a shell runs, that are not quoted, or that end late
            "cat <<'EOF' | sh\ndocker compose up\nEOF", "sh <<'EOF'\ndocker compose up\nEOF",
            "bash -s <<'EOF'\ndocker compose up\nEOF", 'cat <<EOF\n$(docker compose up)\nEOF',
            "cat <<'EOF'\nx\nEOF\ndocker compose up", "cat <<'EOF'\ndocker compose up",
            "cat > f <<'EOF' && docker compose up\nx\nEOF", "sudo sh <<'EOF'\ndocker $C up\nEOF",
            # globs and paths that could still name a subcommand
            'docker compose* up', 'docker comp?se up', 'docker {compose,}/x', 'docker $(echo compose)/x',
            "(cat <<'EOF'\ndocker compose up\nEOF\n) | sh", "tee >(bash) <<'EOF'\ndocker compose up\nEOF",
            "cat > x <<'EOF'\ndocker compose up\nEOF\n. ./x", "python3 - <<'EOF' | sh -s\ndocker compose up\nEOF",
        ):
            with self.subTest(command=command):
                r = self.run_docker_hook({'tool_name': 'Bash', 'tool_input': {'command': command}})
                self.assertEqual(r.returncode, 0, r.stderr)
                out = json.loads(r.stdout)['hookSpecificOutput']
                self.assertEqual(out['hookEventName'], 'PreToolUse')
                self.assertEqual(out['permissionDecision'], 'ask')
                self.assertTrue(out['permissionDecisionReason'])

    def test_docker_hook_stays_out_of_ordinary_commands(self):
        for command in ('docker ps', 'docker build -t x .', 'git status', 'docker container ls',
                        'docker run --rm -v "$PWD":/src alpine id', 'docker -D ps', 'docker',
                        'docker --log-level debug images', 'cd repo && docker ps -a', 'grep -r docker docs',
                        'docker run --rm alpine sh -c "echo $HOME"', 'ls docker-gate',
                        # reading the compose files and settings is not running compose
                        'grep -rn "MEGALINTER_CLIENT_TIMEOUT\\|MEGALINTER_TIMEOUT" .env.example compose.yaml '
                        'scripts/agents-config.py | head',
                        'cat compose.docker.yaml', 'git diff compose.yaml compose.speech.yaml',
                        'sed -n 1,20p compose.override.example.yaml', 'ls docker-compose.yml',
                        'grep COMPOSE_FILE .env', 'python3 -c "import yaml" < Compose.yaml',
                        # compose inside a longer name, docker on its own or before a path
                        'for f in compose*.yaml; do wc -l "$f"; done', 'git checkout -b fix/docker-ask-compose-files',
                        'echo recomposed', 'git grep -n FROM origin/dev -- docker | head',
                        'command -v docker && echo ok', 'ls docker docker/* seaweedfs',
                        # quoted heredocs read as data: a commit message, a script on stdin
                        "cat > msg.txt <<'EOF'\nfix: docker compose up asks\nEOF\ngit commit -F msg.txt",
                        "git commit -F - <<'EOF'\nThe docker compose check, $C and `x`\nEOF",
                        "PYTHONPATH=x python3 - \"$f\" <<'EOF'\nprint('docker $C', 'compose')\nEOF",
                        'git commit -m "$(cat <<\'EOF\'\nuse docker compose\nEOF\n)"'):
            with self.subTest(command=command):
                r = self.run_docker_hook({'tool_name': 'Bash', 'tool_input': {'command': command}})
                self.assertEqual((r.returncode, r.stdout), (0, ''), r.stderr)
        for payload in ('not json', '', '[]', '{"tool_input": 5}', {'tool_name': 'Bash'},
                        {'tool_name': 'Bash', 'tool_input': {'command': None}}):
            with self.subTest(payload=payload):
                r = self.run_docker_hook(payload)
                self.assertEqual((r.returncode, r.stdout), (0, ''), r.stderr)
        # It never allows anything.
        self.assertNotIn('"allow"', (ROOT / 'agents/docker-ask-hook.py').read_text())

    def test_docker_hook_reads_context_modes_code(self):
        # context-mode's MCP server runs code with no Bash rule of its own:
        # ctx_execute's code (any language) and ctx_batch's commands count too.
        execute = 'mcp__plugin_context-mode_context-mode__ctx_execute'
        batch = 'mcp__plugin_context-mode_context-mode__ctx_batch'
        for name, tool_input in (
                (execute, {'language': 'shell', 'code': 'docker compose up'}),
                (execute, {'language': 'python', 'code': 'import subprocess\nsubprocess.run(["docker", "compose", "up"])'}),
                (execute, {'language': 'shell', 'code': '/usr/bin/docker ps'}),
                (batch, {'commands': ['git status', 'docker $C up'], 'queries': ['x']})):
            with self.subTest(tool_input=tool_input):
                r = self.run_docker_hook({'tool_name': name, 'tool_input': tool_input})
                self.assertEqual(json.loads(r.stdout)['hookSpecificOutput']['permissionDecision'], 'ask')
        for name, tool_input in (
                (execute, {'language': 'shell', 'code': 'docker ps'}),
                (execute, {'language': 'python', 'code': 'print(1)', 'intent': 'docker compose'}),
                (batch, {'commands': ['git status', 'docker images'], 'queries': ['compose']}),
                (batch, {'commands': 'docker compose up', 'queries': ['x']}),
                (batch, {'commands': [5, None], 'queries': ['x']})):
            with self.subTest(tool_input=tool_input):
                r = self.run_docker_hook({'tool_name': name, 'tool_input': tool_input})
                self.assertEqual((r.returncode, r.stdout), (0, ''), r.stderr)

    def test_image_installs_the_docker_hook(self):
        dockerfile = (ROOT / 'agents/Dockerfile').read_text()
        self.assertRegex(dockerfile, r'(?m)^COPY agents/docker-ask-hook\.py /usr/local/bin/stack-docker-ask-hook$')
        chmod = dockerfile[dockerfile.index('RUN chmod +x'):].split('\n\n')[0]
        self.assertRegex(chmod, r'(?m)^\s+/usr/local/bin/stack-docker-ask-hook')

    def test_agents_told_about_the_gate(self):
        text = (ROOT / 'agents/managed-CLAUDE.md').read_text()
        self.assertIn('DOCKER_HOST', text)
        self.assertIn('timeout: 900000', text)
        self.assertIn('run_in_background', text)
        for marker in ('403', 'denied', 'docker-gate', 'not approved in time',
                       'could not ask the user'):
            self.assertIn(marker, text)
        self.assertNotIn('refused by docker-gate', text)
        self.assertRegex(text, r"(?is)both are final.*don't retry with other flags")

    def test_bootstrap_registers_local_chrome_devtools(self):
        bootstrap = (ROOT / 'agents/bootstrap.mjs').read_text()
        self.assertIn("'chrome-devtools-local'", bootstrap)
        self.assertIn('--no-sandbox', bootstrap)

    def test_agents_get_browser_sized_shm(self):
        try:
            import yaml
        except ImportError:
            self.skipTest('PyYAML not installed')
        compose = yaml.safe_load((ROOT / 'compose.yaml').read_text())
        self.assertIn('shm_size', compose['services']['agent-base'])

class SupplyChainTests(unittest.TestCase):
    """What the stack pulls or installs at build time is pinned: no image by
    :latest from a registry, no global npm package without an exact version."""

    # Built here, never pulled: their :latest is the local build.
    LOCAL_IMAGE = re.compile(r'^local/')
    # Resolved to the concrete npm version before every build (common.sh
    # export_claude_version), so the image layer follows Claude Code releases.
    NPM_FOLLOWS_RELEASES = {'@anthropic-ai/claude-code'}

    def compose_files(self):
        return sorted(ROOT.glob('compose*.yaml')) + sorted(ROOT.glob('scripts/**/compose*.yaml'))

    def dockerfiles(self):
        return [p for p in ROOT.rglob('Dockerfile*')
                if 'node_modules' not in p.parts and '.git' not in p.parts]

    def test_no_pulled_image_floats(self):
        for path in self.compose_files():
            for n, line in enumerate(path.read_text().splitlines(), 1):
                m = re.match(r'\s*image:\s*(\S+)', line)
                if not m or self.LOCAL_IMAGE.match(m.group(1)):
                    continue
                image = m.group(1)
                where = f'{path.relative_to(ROOT)}:{n}: {image}'
                self.assertNotRegex(image, r':latest(@|$)', where)
                self.assertTrue('@sha256:' in image or re.search(r':[^/:]*\d[^/:]*$', image), where)

    def test_global_npm_installs_are_exact(self):
        for path in self.dockerfiles():
            text = path.read_text()
            args = dict(re.findall(r'(?m)^ARG (\w+)=(\S+)$', text))
            for cmd in re.findall(r'npm install -g((?:[^\n]*\\\n)*[^\n]*)', text):
                for word in shlex.split(cmd.replace('\\\n', ' ')):
                    if word in ('&&', ';', '||'):
                        break
                    if word.startswith('-'):
                        continue
                    # The version follows the last @ that is not a scope's.
                    name, _, version = word[1:].partition('@')
                    name = word[0] + name
                    where = f'{path.relative_to(ROOT)}: {word}'
                    self.assertTrue(version, f'{where}: no version')
                    if name in self.NPM_FOLLOWS_RELEASES:
                        continue
                    var = re.fullmatch(r'\$\{(\w+)\}', version)
                    if var:
                        version = args.get(var.group(1), '')
                    self.assertRegex(version, r'^\d+\.\d+\.\d+(-[\w.]+)?$', where)

    def test_git_sources_are_commits(self):
        bridge = (ROOT / 'mcp-bridge/Dockerfile').read_text()
        self.assertRegex(bridge, r'(?m)^ARG SENTRY_GIT_REF=[0-9a-f]{40}$')
        self.assertIn('test "$(git rev-parse HEAD)" = "$SENTRY_GIT_REF"', bridge)


class DockerWrapperTests(unittest.TestCase):
    """Bash(docker:*) auto-allows the docker command, so /usr/local/bin/docker is
    a wrapper that only lets the real CLI talk to docker-gate: not to a daemon
    the agent's SSH keys or a context could reach, not through a plugin or
    builder the agent wrote, and not into files outside the repositories."""

    GATE = 'tcp://docker-gate:2375'

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.tmp = Path(tmp.name).resolve()
        # The fake real CLI echoes its arguments, records the environment the
        # wrapper gave it and exits 3 on "fail".
        self.seen = self.tmp / 'seen-env'
        self.fake = self.tmp / 'real-docker'
        # Every call is logged. "compose ... config --format json" prints the
        # project the test set (compose.json, or compose-raw.json with
        # --no-interpolate; an empty project if unset; exit 1 for "fail").
        self.calls = self.tmp / 'calls'
        self.fake.write_text('#!/bin/sh\n'
                             f'echo "$DOCKER_CONFIG|$BUILDX_BUILDER|$*" >>{self.calls}\n'
                             f'echo "$PWD" >{self.tmp}/pwd-seen\n'
                             'case " $* " in *" config --format json"*)\n'
                             f'  case " $* " in *" --no-interpolate"*) f={self.tmp}/compose-raw.json ;; *) f={self.tmp}/compose.json ;; esac\n'
                             '  [ -f "$f" ] || { echo \'{"services":{}}\'; exit 0; }\n'
                             '  [ "$(cat "$f")" = fail ] && { echo "compose: no such file, token=SECRET-IN-ERROR" >&2; exit 1; }\n'
                             '  cat "$f"; exit 0 ;;\n'
                             'esac\n'
                             f'{{ echo "DOCKER_CONFIG=$DOCKER_CONFIG"; echo "BUILDX_CONFIG=$BUILDX_CONFIG"; '
                             f'echo "BUILDX_BUILDER=$BUILDX_BUILDER"; [ -d "$BUILDX_CONFIG" ] && echo dir; }} >{self.seen}\n'
                             '[ "$1" = fail ] && exit 3\n'
                             'printf "real %s\\n" "$*"\n')
        self.fake.chmod(0o755)
        # The roots and HOME come from PID 1's environment, which the tests fake.
        self.home = self.tmp / 'home'
        self.repos = self.tmp / 'repos'
        self.data = self.tmp / 'data'
        self.proj = self.repos / 'proj'
        for d in (self.home / '.docker/cli-plugins', self.home / '.claude', self.proj / '.git/hooks',
                  self.proj / 'sub', self.data):
            d.mkdir(parents=True)
        (self.proj / 'link').symlink_to(self.home / '.docker')
        # Compose files the tests name with -f (a missing one is refused).
        for name in ('a.yml', 'c.yml'):
            (self.proj / name).write_text('services: {}\n')
        self.environ = self.tmp / 'environ'
        self.set_pid1_env(HOME=self.home, DOCKER_BIND_ROOTS=f'{self.repos}:{self.data}')
        text = (ROOT / 'agents/docker-wrapper.sh').read_text()
        self.assertRegex(text, r'(?m)^real=/usr/bin/docker$')
        self.assertRegex(text, r'(?m)^environ=/proc/1/environ$')
        text = re.sub(r'(?m)^real=/usr/bin/docker$', f'real={self.fake}', text)
        text = re.sub(r'(?m)^environ=/proc/1/environ$', f'environ={self.environ}', text)
        self.assertRegex(text, r'(?m)^compose_check=/usr/local/lib/docker-agent/compose-check\.sh$')
        text = re.sub(r'(?m)^compose_check=.*$', f'compose_check={ROOT}/agents/docker-compose-check.sh', text)
        self.wrapper = self.tmp / 'docker'
        self.wrapper.write_text(text)
        self.wrapper.chmod(0o755)

    def set_pid1_env(self, **values):
        self.environ.write_bytes(b''.join(f'{k}={v}'.encode() + b'\0' for k, v in values.items()))

    def run_wrapper(self, *args, env=None, cwd=None):
        base = {'PATH': os.environ['PATH'], 'DOCKER_HOST': self.GATE, 'HOME': str(self.home)}
        if env is not None:
            base = {k: v for k, v in {**base, **env}.items() if v is not None}
        return subprocess.run([str(self.wrapper), *args], env=base, capture_output=True, text=True,
                              cwd=cwd or self.proj)

    def assertPasses(self, *args, env=None, cwd=None):
        r = self.run_wrapper(*args, env=env, cwd=cwd)
        self.assertEqual(r.returncode, 0, f'{args}: {r.stderr}')
        self.assertEqual(r.stdout, 'real ' + ' '.join(args) + '\n', args)

    def assertRefused(self, *args, env=None, says=None, cwd=None):
        r = self.run_wrapper(*args, env=env, cwd=cwd)
        self.assertNotEqual(r.returncode, 0, f'{args} {env}: {r.stdout}')
        self.assertNotIn('real ', r.stdout, f'{args} {env} reached the real docker')
        if says:
            self.assertIn(says, r.stderr)

    def test_passes_to_the_real_cli(self):
        for args in (['ps'], ['-D', 'ps'], ['--log-level', 'debug', 'ps'], ['--log-level=warn', 'ps'],
                     ['compose', 'up', '-d'], ['buildx', 'build', '-t', 'x', '.'], ['buildx', 'ls'],
                     ['run', '--rm', '-v', '/src:/src', 'alpine', 'id'], ['--version'],
                     ['exec', 'c', 'sh', '-c', 'echo -H']):
            r = self.run_wrapper(*args)
            self.assertEqual(r.returncode, 0, f'{args}: {r.stderr}')
            self.assertEqual(r.stdout, 'real ' + ' '.join(args) + '\n')

    def test_off_and_foreign_daemons_refused(self):
        self.assertRefused('ps', env={'DOCKER_HOST': None}, says='Docker for the agents is off')
        self.assertRefused('ps', env={'DOCKER_HOST': ''}, says='Docker for the agents is off')
        for host in ('ssh://me@build-host', 'tcp://docker-gate:2376', 'unix:///var/run/docker.sock',
                     'tcp://docker-gate:2375/'):
            self.assertRefused('ps', env={'DOCKER_HOST': host}, says='docker-gate')

    def test_global_options_that_pick_a_daemon_refused(self):
        for args in (['-H', 'ssh://x', 'ps'], ['-Hssh://x', 'ps'], ['-H=ssh://x', 'ps'],
                     ['--host', 'ssh://x', 'ps'], ['--host=ssh://x', 'ps'], ['-D', '-H', 'ssh://x', 'ps'],
                     ['-DH', 'ssh://x', 'ps'], ['-c', 'x', 'ps'], ['--context', 'x', 'ps'],
                     ['--context=x', 'ps'], ['--config', '/tmp/c', 'ps'], ['--config=/tmp/c', 'ps'],
                     ['--tlsverify', 'ps'], ['--log-level']):
            self.assertRefused(*args)

    def test_contexts_and_builders_refused(self):
        for args in (['context', 'ls'], ['context', 'use', 'x'], ['-D', 'context', 'create', 'x'],
                     ['buildx', 'create', '--name', 'x', 'ssh://x'], ['buildx', 'use', 'x'],
                     ['buildx', '--builder', 'x', 'build', '.'], ['buildx', 'build', '--builder=x', '.'],
                     ['build', '--builder', 'x', '.'], ['compose', 'build', '--builder', 'x']):
            self.assertRefused(*args)
        for var in ('DOCKER_CONTEXT', 'DOCKER_CONFIG', 'BUILDX_BUILDER', 'BUILDX_CONFIG'):
            self.assertRefused('ps', env={var: 'x'}, says=var)
            self.assertRefused('ps', env={var: ''}, says=var)

    def test_pins_config_and_a_fresh_buildx_state(self):
        # DOCKER_CONFIG is the read-only one baked into the image (no plugins,
        # aliases or logins of the agent's own); buildx gets the default
        # builder and a state folder made for this call, where no builder
        # file written beforehand can wait.
        r = self.run_wrapper('fail')
        self.assertEqual(r.returncode, 3, r.stderr)
        seen = dict(l.split('=', 1) for l in self.seen.read_text().splitlines() if '=' in l)
        self.assertEqual(seen['DOCKER_CONFIG'], '/etc/docker-agent')
        self.assertEqual(seen['BUILDX_BUILDER'], 'default')
        self.assertRegex(seen['BUILDX_CONFIG'], r'^/tmp/docker-agent-buildx\.\w+$')
        self.assertIn('dir', self.seen.read_text().splitlines())
        self.assertFalse(Path(seen['BUILDX_CONFIG']).exists(), 'the buildx state outlived the call')
        self.run_wrapper('ps')
        again = dict(l.split('=', 1) for l in self.seen.read_text().splitlines() if '=' in l)
        self.assertNotEqual(again['BUILDX_CONFIG'], seen['BUILDX_CONFIG'])

    def test_builder_commands(self):
        # docker builder is docker buildx; only builds on the default builder
        # and commands that only read or prune pass.
        for cmd in ('buildx', 'builder'):
            for rest in (['install'], ['uninstall'], ['create', '--name', 'x', 'ssh://h'], ['use', 'x'],
                         ['rm', 'x'], ['stop'], ['inspect', 'x'], ['inspect', '--bootstrap'], ['dial-stdio'],
                         ['bake'], ['bake', '-f', 'x.hcl'], ['-D', 'bake'], ['--builder', 'x', 'ls'],
                         ['--builder=x', 'ls'], ['history', 'export', 'r', '-o', 'x'], ['history', 'import'],
                         ['history', 'trace'], ['debug', 'build', '.'], ['dap', 'build'], ['--foo', 'ls'],
                         ['build', '--builder', 'x', '.'], ['build', '--builder=x', '.'], ['frob']):
                self.assertRefused(cmd, *rest)
            for rest in (['ls'], ['du'], ['version'], ['prune', '-f'], ['inspect'], ['-D', 'ls'],
                         ['build', '-t', 'x', '.'], ['b', '.'], ['history', 'ls'], ['history', 'logs', 'r'],
                         ['imagetools', 'inspect', 'alpine']):
                self.assertPasses(cmd, *rest)

    def test_builder_flag_only_in_build_commands(self):
        for args in (['build', '--builder', 'x', '.'], ['image', 'build', '--builder=x', '.'],
                     ['compose', 'build', '--builder', 'x'], ['compose', 'up', '--build', '--builder=x']):
            self.assertRefused(*args, says='--builder')
        for args in (['run', 'img', '--builder'], ['run', '--rm', 'alpine', 'echo', '--builder=x'],
                     ['exec', 'c', 'echo', '--builder'], ['container', 'run', 'img', '--builder', 'x']):
            self.assertPasses(*args)

    def test_login_and_trust_refused(self):
        for args in (['login'], ['login', '-u', 'me', 'registry.example'], ['logout'],
                     ['trust', 'key', 'generate', 'me'], ['trust', 'inspect', 'alpine']):
            self.assertRefused(*args)

    def test_file_outputs_outside_the_repos_refused(self):
        home, proj = self.home, self.proj
        for args in (
            # docker cp from a container
            ['cp', 'c:/etc/hostname', f'{home}/.docker/cli-plugins/docker-x'],
            ['cp', 'c:/etc/hostname', f'{home}/.claude/x'],
            ['cp', 'c:/etc/hostname', f'{home}/x'],
            ['cp', 'c:/etc/hostname', '../../../home/x'],
            ['cp', 'c:/etc/hostname', '/etc/x'],
            ['container', 'cp', 'c:/x', f'{home}/.bashrc'],
            ['cp', '-a', 'c:/x', '.git/hooks/pre-commit'],
            ['cp', 'c:/x', f'{proj}/.git'],
            ['cp', 'c:/x', 'sub/.env'],
            ['cp', '-aL', 'c:/x', f'{home}/.ssh/x'],
            ['cp', 'c:/x', 'link/cli-plugins/docker-x'],
            ['cp', 'c:/x', 'link'],
            ['cp', 'c:/root/.hidden', '.'],
            ['cp', 'c:/root/.hidden', 'sub'],
            ['cp', 'c:/x/.', '.'],
            ['cp', 'c:/x/.', str(self.repos)],
            ['cp', 'c:/', '.'],
            ['cp', '-q', 'c:/x/', f'{home}/x'],
            ['compose', 'cp', '-q', 'svc:/x', 'out'],
            ['cp', '--frob', 'c:/x', 'out'],
            ['cp', '-qz', 'c:/x', 'out'],
            ['compose', 'cp', 'svc:/x', f'{home}/.docker/x'],
            ['compose', 'cp', '--index', '1', 'svc:/x', f'{home}/x'],
            ['compose', 'cp', '--index=1', 'svc:/x', '.git/config'],
            ['compose', '-f', 'c.yml', 'cp', 'svc:/x', f'{home}/x'],
            # build outputs
            ['build', '-o', f'type=local,dest={home}/.docker', '.'],
            ['build', '-o', f'{home}/x', '.'],
            ['build', f'--output={home}/x', '.'],
            ['build', '--output', f'type=tar,dest={home}/x.tar', '.'],
            ['build', f'-o{home}/x', '.'],
            ['build', f'-o={home}/x', '.'],
            ['build', '-qo', f'{home}/x', '.'],
            ['build', f'-qo{home}/x', '.'],
            ['build', '-Do', f'{home}/x', '.'],
            ['build', '-xo', 'out', '.'],
            ['build', '-tfoo', '-o', f'{home}/x', '.'],
            ['build', '--tag', '-o', f'--output={home}/x', '.'],
            ['buildx', 'build', '-o', f'type=oci,dest={home}/x.tar', '.'],
            ['buildx', 'b', '-o', f'type=docker,dest={home}/x.tar', '.'],
            ['builder', 'build', '-o', f'{home}/x', '.'],
            ['image', 'build', '-o', f'type=local,DEST={home}/x', '.'],
            ['build', '-o', f'type=local, dest={home}/x', '.'],
            ['build', '-o', f'type=local,dest={proj}/out,dest={home}/x', '.'],
            ['build', '-o', f'type=local,"dest={proj}/out"', '.'],
            ['build', '-o', 'type=local,dest', '.'],
            ['build', '-o', '', '.'],
            ['build', '-o', 'type=local,dest=.', '.'],
            ['build', '-o', '.', '.'],
            ['build', '-o', str(self.repos), '.'],
            ['build', '--cache-to', f'type=local,dest={home}/c', '.'],
            ['build', '--cache-to', f'type=local,"dest={proj}/c"', '.'],
            ['build', '--iidfile', f'{home}/.claude/x', '.'],
            ['build', f'--metadata-file={home}/x', '.'],
            ['buildx', 'build', '--metadata-file', '.git/x', '.'],
            ['build', '-o'],
            # save and export
            ['save', '-o', f'{home}/x.tar', 'alpine'],
            ['image', 'save', f'--output={home}/x', 'alpine'],
            ['save', f'-o{home}/x', 'alpine'],
            ['export', '-o', f'{home}/x', 'c'],
            ['container', 'export', '--output', f'{home}/x', 'c'],
            # cidfiles
            ['run', '--cidfile', f'{home}/.claude/cid', 'alpine'],
            ['create', f'--cidfile={home}/x', 'alpine'],
            ['container', 'run', '--cidfile', f'{home}/x', 'alpine'],
            ['container', 'create', '--cidfile', '.git/x', 'alpine'],
            # compose
            ['compose', 'config', '-o', f'{home}/x'],
            ['compose', '-f', 'c.yml', 'config', f'--output={home}/x'],
            ['compose', 'convert', '-qo', f'{home}/x'],
            ['compose', 'export', '-o', f'{home}/x', 'svc'],
            ['compose', 'bridge', 'convert'],
            ['compose', '--frob', 'up'],
        ):
            self.assertRefused(*args)

    def test_file_outputs_inside_the_repos_pass(self):
        proj = self.proj
        for args in (
            ['cp', 'c:/etc/hostname', f'{proj}/x'],
            ['cp', 'c:/etc/hostname', 'x'],
            ['cp', 'c:/etc/hostname', 'sub'],
            ['cp', 'c:/etc/hostname', 'sub/'],
            ['cp', 'c:/x/.', 'sub'],
            ['cp', 'c:/x/.', 'new'],
            ['cp', 'c:/x', '-'],
            ['cp', './file', 'c:/dst'],
            ['cp', '-', 'c:/dst'],
            ['cp', '-aL', 'c:/x', 'out'],
            ['cp', '-q', 'c:/x', 'out'],
            ['cp', 'c:/', 'sub'],
            ['cp', '--', 'c:/x', 'out'],
            ['container', 'cp', 'c:/x', f'{self.data}/x'],
            ['compose', 'cp', 'svc:/x', 'out'],
            ['compose', 'cp', '--index', '2', 'svc:/x', 'out'],
            ['compose', '-f', 'c.yml', '-p', 'p', 'cp', 'svc:/x', 'out'],
            ['build', '-o', f'type=local,dest={proj}/out', '.'],
            ['build', '-o', 'out', '.'],
            ['build', '-o', '-', '.'],
            ['build', '--output=type=tar,dest=out.tar', '.'],
            ['build', '-o', 'type=image,name=x', '.'],
            ['build', '-o', 'type=local,dest=sub', '.'],
            ['buildx', 'build', '--cache-to', 'type=registry,ref=r', '.'],
            ['build', '--cache-to', 'r', '.'],
            ['build', '--cache-to', 'type=local,dest=cache', '.'],
            ['build', '--iidfile', 'iid', '.'],
            ['build', '--metadata-file', 'meta.json', '.'],
            ['build', '-t', 'x', '-o', 'out', '.'],
            ['image', 'build', '-qo', 'out', '.'],
            ['build', '-tfoo', '.'],
            ['save', '-o', 'img.tar', 'alpine'],
            ['export', '-o', 'c.tar', 'c'],
            ['run', '--cidfile', 'cid', 'alpine'],
            ['compose', 'config', '-o', 'out.yml'],
            ['compose', 'export', '-o', 'x.tar', 'svc'],
            ['compose', '-f', 'a.yml', '-p', 'p', 'up', '-d'],
            ['compose', '--project-directory=.', 'ps'],
        ):
            self.assertPasses(*args)

    def test_roots_come_from_pid_1_not_the_caller(self):
        # The caller's environment cannot widen the roots or move HOME.
        self.assertRefused('cp', 'c:/x', f'{self.home}/x', env={'DOCKER_BIND_ROOTS': '/'})
        self.assertRefused('cp', 'c:/x', f'{self.home}/x', env={'DOCKER_BIND_ROOTS': str(self.home), 'HOME': '/nowhere'})
        # Without roots in PID 1's environment no file output passes.
        self.set_pid1_env(HOME=self.home)
        self.assertRefused('cp', 'c:/x', f'{self.proj}/x', says='DOCKER_BIND_ROOTS')
        self.assertPasses('cp', 'c:/x', '-')
        self.assertPasses('ps')
        # A root under HOME's dot folders does not open them.
        self.set_pid1_env(HOME=self.home, DOCKER_BIND_ROOTS=f'{self.home}/.claude')
        self.assertRefused('cp', 'c:/x', f'{self.home}/.claude/x')
        self.environ.unlink()
        self.assertRefused('cp', 'c:/x', f'{self.proj}/x')

    def test_image_installs_the_wrapper_before_the_real_cli(self):
        dockerfile = (ROOT / 'agents/Dockerfile').read_text()
        self.assertRegex(dockerfile, r'(?m)^COPY agents/docker-wrapper\.sh /usr/local/bin/docker$')
        chmod = dockerfile[dockerfile.index('RUN chmod +x'):].split('\n\n')[0]
        self.assertRegex(chmod, r'(?m)^\s+/usr/local/bin/docker$')
        self.assertTrue(os.access(ROOT / 'agents/docker-wrapper.sh', os.X_OK))

    def test_image_installs_the_compose_check(self):
        # The wrapper sources its compose part from a root-owned file.
        dockerfile = (ROOT / 'agents/Dockerfile').read_text()
        self.assertRegex(dockerfile, r'(?m)^COPY agents/docker-compose-check\.sh /usr/local/lib/docker-agent/compose-check\.sh$')
        self.assertLess(dockerfile.index('compose-check.sh'), dockerfile.index('USER ${USER_NAME}'))
        r = subprocess.run(['bash', '-n', str(ROOT / 'agents/docker-compose-check.sh')], capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr)

    def test_image_has_a_read_only_docker_config(self):
        dockerfile = (ROOT / 'agents/Dockerfile').read_text()
        block = next(b for b in dockerfile.split('\n\n') if 'RUN install -d -m 0755 /etc/docker-agent' in b)
        run = block[block.index('RUN install -d'):]
        self.assertIn("printf '{}\\n' > /etc/docker-agent/config.json", run)
        self.assertIn('chmod 0444 /etc/docker-agent/config.json', run)
        self.assertIn('install -d -m 0755 /etc/docker-agent', run)
        self.assertNotIn('cli-plugins', run)
        self.assertRegex((ROOT / 'agents/docker-wrapper.sh').read_text(), r'(?m)^config=/etc/docker-agent$')

    # --- Fix wave 3: compose projects and local sources ----------------------

    def project(self, services=None, raw=None, **top):
        """The project "docker compose config --format json" prints: the
        interpolated one, and with raw the --no-interpolate one."""
        (self.tmp / 'compose.json').write_text(json.dumps({'services': services or {}, **top}))
        if raw is not None:
            (self.tmp / 'compose-raw.json').write_text(json.dumps({'services': raw}))

    def calls_made(self):
        return self.calls.read_text().splitlines() if self.calls.exists() else []

    STARTS = (['up', '-d'], ['run', '--rm', 'svc'], ['create'], ['start'], ['restart'], ['build'],
              ['scale', 'svc=2'], ['pull'], ['push'], ['down'], ['rm', '-f'], ['stop'], ['kill'],
              ['publish', 'r/x'])

    def test_compose_provider_refused_before_anything_runs(self):
        # Compose runs services.X.provider.type as a local program, outside
        # the gate. The wrapper resolves the project first and refuses.
        self.project({'svc': {'provider': {'type': 'sh', 'options': {'c': 'touch /tmp/x'}}}})
        for rest in self.STARTS:
            self.calls.unlink(missing_ok=True)
            self.assertRefused('compose', *rest, says='provider')
            self.assertTrue(all(' config --format json' in c for c in self.calls_made()), (rest, self.calls_made()))
        self.assertRefused('compose', '-f', 'a.yml', '-p', 'p', 'up', says='provider')

    def test_compose_check_covers_every_subcommand_but_ls_and_version(self):
        # Even docker compose config reads env files and prints them, so the
        # project is checked before every subcommand that loads it.
        self.project({'svc': {'provider': {'type': 'sh'}}})
        for rest in (['ps'], ['logs', 'svc'], ['images'], ['exec', 'svc', 'sh'], ['config'], ['convert'],
                     ['config', '--environment'], ['top'], ['port', 'svc', '80'], ['cp', 'svc:/x', 'out'],
                     ['export', '-o', 'x.tar', 'svc'], ['events'], ['attach', 'svc'], ['pause'], ['unpause'],
                     ['stats'], ['wait', 'svc'], ['volumes'], ['commit', 'svc', 'img']):
            self.assertRefused('compose', *rest, says='provider')
        for rest in (['ls'], ['version'], ['ls', '-a']):
            self.calls.unlink(missing_ok=True)
            self.assertPasses('compose', *rest)
            self.assertEqual(len(self.calls_made()), 1, self.calls_made())
        for rest in (['bridge', 'convert'], ['alpha', 'x'], ['frob']):
            self.assertRefused('compose', *rest, says='not known')

    def test_compose_config_does_not_print_home_env_files(self):
        # The env files are checked in the uninterpolated project, before the
        # interpolated run (or the command) reads them.
        self.project({'svc': {'image': 'x'}}, raw={'svc': {'env_file': [{'path': f'{self.home}/.aws/credentials'}]}})
        for rest in (['config'], ['config', '--environment'], ['convert'], ['up']):
            self.calls.unlink(missing_ok=True)
            self.assertRefused('compose', *rest, says='dot folders')
            calls = self.calls_made()
            self.assertEqual(len(calls), 1, calls)
            self.assertIn('--no-interpolate', calls[0])

    def test_compose_check_hides_the_uninterpolated_errors(self):
        # An error of compose config can quote a file it read; the first,
        # uninterpolated run's errors are not shown.
        (self.tmp / 'compose-raw.json').write_text('fail')
        r = self.run_wrapper('compose', 'config')
        self.assertNotEqual(r.returncode, 0)
        self.assertNotIn('SECRET-IN-ERROR', r.stderr + r.stdout)
        self.assertIn('could not be resolved', r.stderr)

    def test_compose_check_runs_config_with_the_same_options_and_pinned_env(self):
        self.project({'svc': {'image': 'alpine'}})
        self.assertPasses('compose', '-f', 'a.yml', '-p', 'p', '--env-file', 'e.env', 'up', '-d')
        calls = self.calls_made()
        self.assertEqual(len(calls), 3, calls)
        for call in calls[:2]:
            self.assertTrue(call.startswith('/etc/docker-agent|default|compose -f a.yml -p p --env-file e.env '
                                            '--profile * config --format json'), call)
        # The uninterpolated run comes first; it reads no env file.
        self.assertIn('--no-interpolate', calls[0])
        self.assertNotIn('--no-interpolate', calls[1])
        self.assertTrue(calls[2].endswith('|compose -f a.yml -p p --env-file e.env up -d'), calls[2])
        # A project compose cannot resolve is refused.
        (self.tmp / 'compose.json').write_text('fail')
        self.assertRefused('compose', 'up', says='could not be resolved')
        (self.tmp / 'compose.json').write_text('not json')
        self.assertRefused('compose', 'up')
        # The compose file from stdin would be read by the check, not by up.
        self.project({})
        self.assertRefused('compose', '-f', '-', 'up', says='stdin')

    def test_compose_build_and_file_sources_outside_the_repos_refused(self):
        home, proj = self.home, self.proj

        def svc(**build):
            return {'svc': {'image': 'x', 'build': {'context': str(proj), **build}}}

        for services, top, says in (
            (svc(ssh=['default']), {}, 'ssh'),
            (svc(ssh={'default': None}), {}, 'ssh'),
            (svc(context=f'{home}/.ssh'), {}, None),
            (svc(context=str(home)), {}, None),
            (svc(context='relative/dir'), {}, None),
            (svc(dockerfile=f'{home}/.ssh/id_ed25519'), {}, None),
            (svc(dockerfile='../../../home/.ssh/id'), {}, None),
            (svc(additional_contexts={'k': f'{home}/.ssh'}), {}, None),
            (svc(additional_contexts={'k': 'oci-layout:///tmp/x'}), {}, None),
            (svc(cache_to=['type=local,dest=/tmp/c']), {}, 'cache_to'),
            (svc(cache_to=['type=local', f'dest={proj}/c']), {}, 'cache_to'),
            (svc(cache_from=[f'type=local,src={home}/.docker']), {}, None),
            (svc(secrets=[{'source': 's'}]), {'secrets': {'s': {'environment': 'GITHUB_TOKEN'}}}, 'environment'),
            (svc(secrets=[{'source': 's'}]), {'secrets': {'s': {'file': f'{home}/.ssh/id_ed25519'}}}, None),
            ({'svc': {'image': 'x', 'secrets': [{'source': 's'}]}}, {'secrets': {'s': {'file': '/etc/shadow'}}}, None),
            ({'svc': {'image': 'x'}}, {'configs': {'c': {'environment': 'HOME'}}}, 'environment'),
            ({'svc': {'image': 'x', 'models': {'m': None}}}, {}, 'models'),
            ({'svc': {'image': 'x'}}, {'models': {'m': {'model': 'ai/x'}}}, 'models'),
            ({'svc': {'image': 'x', 'build': 'not an object'}}, {}, None),
        ):
            with self.subTest(services=services, top=top):
                self.project(services, **top)
                self.assertRefused('compose', 'up', '--build', says=says)

    def test_compose_env_and_label_files_outside_the_repos_refused(self):
        # config resolves env_file into environment, so the check reads the
        # paths from the uninterpolated project; a variable in one is refused.
        home, proj = self.home, self.proj
        for raw, says in (
            ({'svc': {'env_file': [{'path': f'{home}/.ssh/id_ed25519', 'required': True}]}}, None),
            ({'svc': {'env_file': [f'{home}/x']}}, None),
            ({'svc': {'env_file': [{'path': f'{proj}/${{X}}'}]}}, 'variable'),
            ({'svc': {'label_file': [f'{home}/.claude/x']}}, None),
            ({'svc': {'provider': {'type': 'sh'}}}, 'provider'),
        ):
            with self.subTest(raw=raw):
                self.project({'svc': {'image': 'x'}}, raw=raw)
                self.assertRefused('compose', 'up', says=says)

    def test_compose_project_inside_the_repos_passes(self):
        proj = self.proj
        self.project(
            {'web': {'image': 'x', 'build': {
                'context': f'{proj}/sub', 'dockerfile': 'Dockerfile.dev',
                'additional_contexts': {'a': 'docker-image://alpine', 'b': 'service:db', 'c': f'{proj}/sub',
                                        'd': 'https://github.com/x/y.git', 'e': 'target:base'},
                'cache_to': ['type=registry,ref=r/c'], 'cache_from': ['r/c', f'type=local,src={proj}/cache'],
                'secrets': [{'source': 's'}]}, 'secrets': [{'source': 's'}], 'configs': [{'source': 'c'}]},
             'git': {'image': 'y', 'build': {'context': 'https://github.com/x/y.git#main', 'dockerfile': 'D'}},
             'ssh': {'image': 'z', 'build': {'context': 'git@github.com:x/y.git'}},
             'db': {'image': 'postgres', 'develop': {'watch': []}}},
            raw={'web': {'env_file': [{'path': f'{proj}/web.env'}], 'label_file': [f'{proj}/labels']}},
            secrets={'s': {'file': f'{proj}/secret.txt'}, 'e': {'external': True}},
            configs={'c': {'file': f'{proj}/conf'}, 'd': {'content': 'x'}})
        for rest in self.STARTS:
            self.assertPasses('compose', *rest)

    def test_compose_watch_refused(self):
        self.project({})
        for rest in (['watch'], ['up', '--watch'], ['up', '-w'], ['up', '-dw'], ['up', '--watch=true'],
                     ['alpha', 'watch']):
            self.assertRefused('compose', *rest)
        self.assertPasses('compose', 'up', '-d', '--wait')

    def test_compose_build_options(self):
        self.project({})
        for rest in (['build', '--ssh', 'default'], ['build', '--ssh=default'], ['build', '--builder', 'x'],
                     ['up', '--build', '--builder=x']):
            self.assertRefused('compose', *rest)
        # --builder is a compose option only for build (and up); elsewhere it
        # belongs to the command run in the container.
        for rest in (['exec', 'svc', 'tool', '--builder', 'x'], ['logs', '--builder']):
            self.assertPasses('compose', *rest)

    def test_compose_files_named_outside_the_repos_refused(self):
        home, proj = self.home, self.proj
        self.project({})
        for args in (['compose', '-f', f'{home}/.ssh/id_ed25519', 'config'],
                     ['compose', f'--file={home}/x.yml', 'ps'],
                     ['compose', f'-f{home}/x.yml', 'ps'],
                     ['compose', '--env-file', f'{home}/.ssh/id_ed25519', 'config'],
                     ['compose', '--project-directory', str(home), 'up'],
                     ['compose', 'run', '--env-from-file', f'{home}/.ssh/id', 'svc']):
            self.assertRefused(*args)
        # COMPOSE_* settings are not supported for the agents, whatever their value.
        for var, value in (('COMPOSE_FILE', f'{proj}/a.yml:{home}/b.yml'), ('COMPOSE_ENV_FILES', f'{home}/.env'),
                           ('COMPOSE_PROJECT_DIRECTORY', str(home)), ('COMPOSE_PATH_SEPARATOR', ';'),
                           ('COMPOSE_FILE', f'{proj}/a.yml'), ('COMPOSE_ENV_FILES', 'e.env'),
                           ('COMPOSE_PROJECT_DIRECTORY', str(proj)), ('COMPOSE_FILE', '')):
            self.assertRefused('compose', 'ps', env={var: value}, says=var)
        for args in (['compose', '-f', 'a.yml', '--env-file', 'e.env', 'config'],
                     ['compose', '-f', 'oci://registry/x:1', 'ls'],
                     ['compose', 'run', '--env-from-file', 'web.env', 'svc']):
            self.assertPasses(*args)

    def test_compose_file_found_outside_the_repos_refused(self):
        # Without -f compose takes compose.yaml from the current folder or
        # the nearest folder above; that file follows the source rule too.
        (self.home / 'compose.yaml').write_text('services: {}\n')
        (self.home / 'deep').mkdir()
        self.project({})
        for cwd in (self.home, self.home / 'deep'):
            self.assertRefused('compose', 'up', cwd=cwd, says='compose.yaml')
            self.assertRefused('compose', 'ps', cwd=cwd, says='compose.yaml')
        (self.home / '.claude' / 'docker-compose.yml').write_text('services: {}\n')
        self.assertRefused('compose', 'up', cwd=self.home / '.claude')
        self.assertPasses('compose', '-f', f'{self.proj}/a.yml', 'up', cwd=self.home)
        self.assertPasses('compose', '--project-directory', str(self.proj), 'ps', cwd=self.home)
        self.assertRefused('compose', 'ps', cwd=self.home, env={'COMPOSE_FILE': f'{self.proj}/a.yml'})
        (self.proj / 'compose.yaml').write_text('services: {}\n')
        self.assertPasses('compose', 'up', cwd=self.proj / 'sub')

    def compose_yaml(self, text, name='compose.yaml', where=None):
        path = (where or self.proj) / name
        path.write_bytes(text if isinstance(text, bytes) else text.encode())
        return path

    INCLUDES = (
        'include:\n  - inc.yaml\nservices: {}\n',
        'include:\n  - path: inc2.yaml\n    env_file: /home/x/.aws/credentials\n',
        'services: {}\ninclude: [inc.yaml]\n',
        '{"services": {}, "include": ["inc.yaml"]}\n',
        "'include': [inc.yaml]\n",
        '? include\n: [inc.yaml]\n',
        'x: &a include\n*a : [inc.yaml]\n',
        'services:\n  a:\n    extends:\n      file: /home/x/.c/b.yml\n      service: b\n',
        'services:\n  a:\n    extends: {file: b.yml, service: b}\n',
        '"\\u0069nclude": [inc.yaml]\n',
        '"\\x69nclude": [inc.yaml]\n',
        '"inc\\\nlude": [inc.yaml]\n',
        '\ufeffinclude: [x]\n'.encode('utf-16'),
    )

    def test_compose_include_and_extends_file_refused(self):
        # include: (with its own env_file) and extends: file: feed other
        # files into the project unseen; they are refused before any compose
        # config runs, in every compose file compose would load.
        self.project({})
        for text in self.INCLUDES:
            with self.subTest(text=text):
                for name, args, env in (('compose.yaml', [], None), ('a.yml', ['-f', 'a.yml'], None),
                                        ('c.yml', [], {'COMPOSE_FILE': f'{self.proj}/c.yml'}),
                                        ('compose.override.yaml', [], None)):
                    if name == 'compose.override.yaml':
                        self.compose_yaml('services: {}\n')
                    path = self.compose_yaml(text, name)
                    self.calls.unlink(missing_ok=True)
                    self.assertRefused('compose', *args, 'config', env=env)
                    self.assertEqual(self.calls_made(), [], 'compose config ran first')
                    path.unlink()
                for f in self.proj.glob('*.y*ml'):
                    f.unlink()
        r = self.run_wrapper('compose', 'up')  # no compose file at all: nothing to scan
        self.compose_yaml(self.INCLUDES[0])
        self.assertRefused('compose', 'up', says='include: and extends: with file: are not supported for the agents')

    def test_compose_settings_in_env_files_refused(self):
        # Compose reads COMPOSE_FILE and the other COMPOSE_* settings from the
        # env files it loads, in more forms than the wrapper should parse
        # (KEY: value, export, quotes) and relative to its own working folder.
        # Any env file compose would load that mentions COMPOSE_ is refused,
        # before any compose config runs.
        self.project({})
        self.compose_yaml('services: {}\n')
        self.compose_yaml('include:\n  - path: inc.yml\n    env_file: /home/x/.config/sec.env\n', 'evil.yml')
        (self.proj / 'envs').mkdir()
        (self.proj / 'envs' / 'e.env').write_text('COMPOSE_FILE=evil.yml\n')
        cases = (
            # the reviewer's three leaks
            (['--env-file', 'envs/e.env', 'config'], None, None),
            (['config'], 'COMPOSE_FILE: evil.yml\n', None),
            (['config'], None, {'COMPOSE_ENV_FILES': 'envs/e.env'}),
            # other spellings
            (['up'], 'export COMPOSE_FILE=evil.yml\n', None),
            (['up'], '  COMPOSE_FILE = "evil.yml"\n', None),
            (['up'], "COMPOSE_PROJECT_DIRECTORY='.'\n", None),
            (['up'], 'FOO=1\ncompose_file=evil.yml\n', None),
            (['up'], 'COMPOSE_PROFILES=a\n', None),
        )
        for args, dotenv, env in cases:
            with self.subTest(args=args, dotenv=dotenv, env=env):
                if dotenv is None:
                    (self.proj / '.env').unlink(missing_ok=True)
                else:
                    (self.proj / '.env').write_text(dotenv)
                self.calls.unlink(missing_ok=True)
                self.assertRefused('compose', *args, env=env, says='COMPOSE_')
                self.assertEqual(self.calls_made(), [], 'compose config ran')
        # An ordinary .env passes.
        (self.proj / '.env').write_text('FOO=bar\nexport A=1\n')
        self.assertPasses('compose', 'up')
        self.assertPasses('compose', 'ps', cwd=self.proj / 'sub')
        # A .env compose may read from the current folder is a source too.
        (self.home / '.claude' / '.env').write_text('S=1\n')
        self.assertRefused('compose', '-f', f'{self.proj}/compose.yaml', 'config', cwd=self.home / '.claude',
                           says='dot folders')

    def test_compose_file_set_is_certain(self):
        self.project({})
        # A compose file named by -f must exist (compose may read it from
        # another folder than the wrapper would).
        self.assertRefused('compose', '-f', 'missing.yml', 'config', says='no such compose file')
        self.assertRefused('compose', '--file=missing.yml', 'up', says='no such compose file')
        # A relative -f with another project folder is refused.
        (self.proj / 'sub' / 'compose.yaml').write_text('include: [x]\n')
        self.assertRefused('compose', '--project-directory', 'sub', '-f', 'compose.yaml', 'config',
                           says='absolute path')
        self.assertRefused('compose', '--project-directory', 'sub', 'config', says='include')
        self.assertPasses('compose', '--project-directory', '.', '-f', 'a.yml', 'config')
        self.assertPasses('compose', '--project-directory', 'sub', '-f', f'{self.proj}/a.yml', 'config')

    def test_compose_only_as_docker_compose(self):
        # The ask rule Bash(docker compose:*) only matches commands that start
        # with "docker compose", so no global option may come first.
        self.project({})
        for args in (['-D', 'compose', 'ps'], ['--debug', 'compose', 'up'], ['--log-level', 'debug', 'compose', 'ls'],
                     ['--log-level=warn', 'compose', 'version'], ['-l', 'info', 'compose', 'config']):
            self.assertRefused(*args, says='docker compose')
        self.assertPasses('compose', 'ps')
        self.assertPasses('-D', 'ps')

    def test_compose_env_file_must_be_a_regular_file(self):
        # A FIFO could serve the wrapper's check one content and compose
        # another; a symlink to a regular file that passed is fine.
        self.project({})
        self.compose_yaml('services: {}\n')
        os.mkfifo(self.proj / '.env')
        self.assertRefused('compose', 'up', says='regular file')
        (self.proj / '.env').unlink()
        os.mkfifo(self.proj / 'f.env')
        self.assertRefused('compose', '--env-file', 'f.env', 'up', says='regular file')
        (self.proj / 'real.env').write_text('FOO=bar\n')
        (self.proj / '.env').symlink_to(self.proj / 'real.env')
        self.assertPasses('compose', 'up')

    def test_compose_env_next_to_a_symlinked_compose_file(self):
        # Compose reads .env from the folder of the -f path as given, not
        # from the folder its symlink leads to.
        self.project({})
        (self.data / 'real').mkdir()
        (self.data / 'real' / 'c.yml').write_text('services: {}\n')
        (self.proj / 'l.yml').symlink_to(self.data / 'real' / 'c.yml')
        (self.proj / '.env').write_text('COMPOSE_FILE=evil.yml\n')
        self.assertRefused('compose', '-f', f'{self.proj}/l.yml', 'up', cwd=self.data, says='COMPOSE_')
        (self.proj / '.env').write_text('FOO=bar\n')
        self.assertPasses('compose', '-f', f'{self.proj}/l.yml', 'up', cwd=self.data)

    def test_compose_sees_the_physical_working_folder(self):
        # Compose walks up the logical $PWD for compose.yaml; the wrapper
        # makes it the physical folder, the one it checked itself.
        self.project({})
        (self.data / 'lnk').symlink_to(self.proj / 'sub')
        self.compose_yaml('include: [x]\n', where=self.data)
        logical = self.data / 'lnk'
        self.assertPasses('compose', 'up', cwd=logical, env={'PWD': str(logical)})
        self.assertEqual((self.tmp / 'pwd-seen').read_text().strip(), str(self.proj / 'sub'))
        self.assertPasses('build', '.', cwd=logical, env={'PWD': str(logical)})
        self.assertEqual((self.tmp / 'pwd-seen').read_text().strip(), str(self.proj / 'sub'))

    def test_working_folder_must_exist(self):
        # A deleted current folder gives pwd -P "."; nothing is checked
        # against that.
        script = f'mkdir {self.tmp}/gone && cd {self.tmp}/gone && rmdir {self.tmp}/gone && exec {self.wrapper} ps'
        r = subprocess.run(['bash', '-c', script], env={'PATH': os.environ['PATH'], 'DOCKER_HOST': self.GATE,
                                                       'HOME': str(self.home)}, capture_output=True, text=True)
        self.assertNotEqual(r.returncode, 0)
        self.assertNotIn('real ', r.stdout)

    def test_compose_bake_setting_refused(self):
        self.project({})
        for value in ('true', 'false', ''):
            self.assertRefused('compose', 'build', env={'COMPOSE_BAKE': value}, says='COMPOSE_BAKE')
        self.assertPasses('compose', 'version', env={'COMPOSE_BAKE': 'true'})

    def test_compose_ls_and_version_load_no_project(self):
        (self.proj / '.env').write_text('COMPOSE_PROJECT_DIRECTORY=.\n')
        self.compose_yaml('include: [x]\n')
        for args, env in ((['ls'], None), (['version'], None), (['-f', 'missing.yml', 'ls'], None),
                          (['ls'], {'COMPOSE_FILE': 'x.yml'}), (['version'], {'COMPOSE_PROJECT_DIRECTORY': '/'})):
            self.calls.unlink(missing_ok=True)
            self.assertPasses('compose', *args, env=env)
            self.assertEqual(len(self.calls_made()), 1, self.calls_made())

    def test_compose_files_that_cannot_be_scanned_refused(self):
        self.project({})
        self.assertRefused('compose', '-f', 'oci://registry/x:1', 'up', says='remote')
        self.assertRefused('compose', '-f', 'https://github.com/x/y.git', 'config', says='remote')
        self.assertPasses('compose', '-f', 'oci://registry/x:1', 'version')
        # Words that only look alike pass.
        self.compose_yaml('services:\n  a:\n    image: x\n    command: ["--include-dirs", "my_include"]\n'
                          '    extends: {service: base}\n  base:\n    image: x\n')
        self.assertPasses('compose', 'up')

    def test_local_sources_outside_the_repos_refused(self):
        home, proj = self.home, self.proj
        (proj / 'secret.txt').write_text('s')
        for args in (
            # docker cp into a container
            ['cp', f'{home}/.ssh', 'c:/x'],
            ['cp', f'{home}/.claude/.credentials.json', 'c:/x'],
            ['cp', '../../home/x', 'c:/x'],
            ['compose', 'cp', f'{home}/x', 'svc:/x'],
            ['cp', 'link', 'c:/x'],
            # build context, Dockerfile, named contexts, secrets, ssh, cache
            ['build', str(home)],
            ['build', '-t', 'x', f'{home}/.ssh'],
            ['buildx', 'build', '--load', '../../home'],
            ['image', 'build', '--', str(home)],
            ['build', '-f', f'{home}/.ssh/id_ed25519', '.'],
            ['build', f'--file={home}/x', '.'],
            ['build', f'-f{home}/x', '.'],
            ['build', '-qf', f'{home}/x', '.'],
            ['build', '--build-context', f'k={home}/.ssh', '.'],
            ['build', f'--build-context=k={home}', '.'],
            ['build', '--build-context', 'k=oci-layout:///tmp/x', '.'],
            ['build', '--build-context', 'nokey', '.'],
            ['build', '--secret', f'id=x,src={home}/.ssh/id_ed25519', '.'],
            ['build', '--secret', f'id=x,source={home}/x', '.'],
            ['build', f'--secret=src={home}/x,id=x', '.'],
            ['build', '--secret', 'id=x,env=GITHUB_TOKEN', '.'],
            ['build', '--secret', 'id=GITHUB_TOKEN', '.'],
            ['build', '--secret', 'type=env,id=x,src=GITHUB_TOKEN', '.'],
            ['build', '--secret', f'"id=x,src={proj}/secret.txt"', '.'],
            ['build', '--secret', f'id=x,src={proj}/secret.txt,frob=1', '.'],
            ['build', '--ssh', 'default', '.'],
            ['build', f'--ssh=default={home}/.ssh/id_ed25519', '.'],
            ['buildx', 'build', '--ssh', 'x', '.'],
            ['build', '--cache-from', f'type=local,src={home}/.docker', '.'],
            ['build', '--policy', f'filename={home}/x.rego', '.'],
            ['build', '--frob', 'x', '.'],
            ['build', '-Z', '.'],
            # files read into a container's environment or labels
            ['run', '--env-file', f'{home}/.ssh/id_ed25519', 'img'],
            ['create', '--label-file', f'{home}/x', 'img'],
            ['container', 'run', '--env-file', f'{home}/x', 'img'],
            ['container', 'create', f'--label-file={home}/x', 'img'],
            ['exec', '--env-file', f'{home}/x', 'c', 'sh'],
            ['container', 'exec', '--env-file', f'{home}/x', 'c', 'sh'],
            ['run', '--security-opt', f'seccomp={home}/x.json', 'img'],
            # images from local files
            ['load', '-i', f'{home}/.ssh/id_ed25519'],
            ['load', f'--input={home}/x'],
            ['load', f'-qi{home}/x'],
            ['image', 'load', '-i', f'{home}/x'],
            ['import', f'{home}/.ssh/id_ed25519'],
            ['import', '-m', 'msg', f'{home}/x', 'img:1'],
            ['image', 'import', f'{home}/x'],
            ['import', '--frob', 'x'],
        ):
            self.assertRefused(*args)

    def test_sources_may_be_dot_files_in_the_repos(self):
        # Reading a repository's own dot files is harmless (the agent reads
        # them anyway); only HOME's dot folders and paths outside the repos
        # are refused for sources. Outputs keep the dot rule.
        home, proj = self.home, self.proj
        for args in (['run', '--env-file', '.env', 'img'], ['run', f'--env-file={proj}/.env', 'img'],
                     ['build', '--secret', f'id=x,src={proj}/.secrets/x', '.'],
                     ['build', '-f', '.devcontainer/Dockerfile', '.'], ['build', '.github'],
                     ['container', 'cp', '.git/config', 'c:/x'], ['load', '-i', '.cache/img.tar'],
                     ['import', '.cache/img.tar'], ['create', '--label-file', '.labels', 'img'],
                     ['compose', '--env-file', '.env', 'config'],
                     ['compose', 'run', f'--env-from-file={proj}/.env', 'svc']):
            self.assertPasses(*args)
        self.project({'svc': {'image': 'x', 'build': {
                         'context': f'{proj}/.devcontainer', 'dockerfile': '.Dockerfile',
                         'additional_contexts': {'g': f'{proj}/.github'}, 'secrets': [{'source': 's'}]}}},
                     raw={'svc': {'env_file': [{'path': f'{proj}/.env'}], 'label_file': [f'{proj}/.labels']}},
                     secrets={'s': {'file': f'{proj}/.secrets/x'}}, configs={'c': {'file': f'{proj}/.env'}})
        self.assertPasses('compose', 'up', '--build')
        for args in (['cp', f'{home}/.ssh', 'c:/x'], ['run', '--env-file', f'{home}/.ssh/x', 'img'],
                     ['cp', 'c:/x', f'{proj}/.git/hooks/y'], ['cp', 'c:/x', '.env'],
                     ['build', '-o', f'type=local,dest={proj}/.out', '.']):
            self.assertRefused(*args)
        self.project({}, raw={'svc': {'env_file': [{'path': f'{home}/.claude/x'}]}})
        self.assertRefused('compose', 'up', says='dot folders')

    def test_local_sources_inside_the_repos_pass(self):
        proj = self.proj
        for args in (
            ['cp', 'secret.txt', 'c:/x'],
            ['cp', f'{proj}/sub', 'c:/x'],
            ['cp', '-', 'c:/x'],
            ['build', '.'],
            ['build', '-t', 'x', '-f', 'sub/Dockerfile', 'sub'],
            ['build', '-f', '-', '.'],
            ['build', '-'],
            ['build', 'https://github.com/x/y.git#main'],
            ['build', 'git@github.com:x/y.git'],
            ['buildx', 'build', '--load', '--push', '--pull', '--no-cache', '--check', '-q', '.'],
            ['build', '--platform', 'linux/amd64', '--build-arg', 'A=1', '--label', 'l=1', '--target', 't', '.'],
            ['build', '--sbom', 'true', '--provenance', 'mode=max', '--progress', 'plain', '.'],
            ['build', '--build-context', 'k=sub', '.'],
            ['build', '--build-context', 'k=docker-image://alpine', '.'],
            ['build', '--build-context', 'k=https://github.com/x/y.git', '.'],
            ['build', '--build-context', 'k=target:base', '.'],
            ['build', '--secret', f'id=x,src={proj}/secret.txt', '.'],
            ['build', '--secret', 'id=x,type=file,source=secret.txt', '.'],
            ['build', '--cache-from', 'r/c', '--cache-from', 'type=local,src=cache', '.'],
            ['build', '--policy', 'filename=policy.rego,strict=true', '.'],
            ['build', '--shm-size', '1g', '--ulimit', 'nofile=1024', '-m', '1g', '.'],
            ['run', '--env-file', 'web.env', 'img'],
            ['run', '--security-opt', 'seccomp=unconfined', '--security-opt', 'no-new-privileges', 'img'],
            ['run', '--security-opt', 'seccomp=sub/profile.json', 'img'],
            ['exec', '--env-file', 'web.env', 'c', 'sh'],
            ['load', '-i', 'img.tar'],
            ['load'],
            ['load', '-i', '-'],
            ['import', 'img.tar', 'img:1'],
            ['import', '-', 'img:1'],
            ['import', 'https://example.com/x.tar'],
            ['import', '-c', 'CMD ["sh"]', 'img.tar'],
        ):
            self.assertPasses(*args)


class DindEntitlementTests(unittest.TestCase):
    """dockerd's BuildKit allows RUN --network=host by default, which would run
    build steps in dind's own network namespace: dind's entrypoint switches the
    network-host entitlement off in /etc/docker/daemon.json."""

    def setUp(self):
        try:
            import yaml
        except ImportError:
            self.skipTest('PyYAML not installed')
        compose = yaml.safe_load((ROOT / 'compose.docker.yaml').read_text())
        script = compose['services']['dind']['entrypoint'][2].replace('$$', '$')
        start = script.index('daemon_json=/etc/docker/daemon.json')
        end = script.index('# The API listens')
        self.block = script[start:end]

    def run_block(self, content=None):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / 'etc-docker' / 'daemon.json'
            if content is not None:
                path.parent.mkdir()
                path.write_text(content)
            block = self.block.replace('/etc/docker', str(path.parent))
            r = subprocess.run(['sh', '-euc', block], capture_output=True, text=True)
            return r, (path.read_text() if path.exists() else None)

    def test_written_when_missing_or_empty(self):
        for content in (None, '', '{}\n', '  { }  '):
            r, out = self.run_block(content)
            self.assertEqual(r.returncode, 0, r.stderr)
            self.assertEqual(json.loads(out), {'builder': {'entitlements': {'network-host': False}}}, content)

    def test_merged_into_an_existing_file(self):
        r, out = self.run_block('{\n  "registry-mirrors": ["https://mirror.example"]\n}\n')
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(json.loads(out), {'builder': {'entitlements': {'network-host': False}},
                                           'registry-mirrors': ['https://mirror.example']})
        # Run again (a container restart): unchanged.
        r2, out2 = self.run_block(out)
        self.assertEqual((r2.returncode, out2), (0, out))

    def test_refuses_what_it_cannot_merge(self):
        for content in ('{"builder":{"gc":{"enabled":true}}}',
                        '{"builder":{"entitlements":{"network-host":true}}}',
                        '["not an object"]'):
            r, out = self.run_block(content)
            self.assertNotEqual(r.returncode, 0, content)
            self.assertEqual(out, content)


class DockerGateCITests(unittest.TestCase):
    def test_ci_and_make_test_run_docker_gate(self):
        ci = (ROOT / '.github/workflows/ci.yml').read_text()
        step = ci[ci.index('- name: docker-gate'):].split('\n\n')[0]
        self.assertIn('working-directory: docker-gate', step)
        for cmd in ('go build ./...', 'go vet ./...', 'go test -count=1 ./...'):
            self.assertIn(cmd, step)
        test_target = re.search(r'(?ms)^test:.*?(?=^\S|\Z)', (ROOT / 'Makefile').read_text()).group(0)
        self.assertIn('cd docker-gate && go test ./...', test_target)


class DocsTests(unittest.TestCase):
    def test_mermaid_blocks_have_no_semicolons(self):
        # Mermaid ends a statement at ';', so one inside a label or message breaks
        # the whole diagram on GitHub ("Parse error ... got ','").
        found = []
        for path in sorted((ROOT / 'docs').rglob('*.md')) + [ROOT / 'README.md']:
            for block in re.findall(r'```mermaid\n(.*?)```', path.read_text(), re.S):
                found += [f'{path.relative_to(ROOT)}: {line.strip()}' for line in block.splitlines() if ';' in line]
        self.assertEqual(found, [], 'use a comma or a new line instead of ";" in Mermaid')

    def test_docker_how_to_linked(self):
        # Docker for the agents is opt-in and brings a privileged dind: the how-to
        # must exist, say how to switch it on and off and what stays behind, and
        # be reachable from the README, the how-to index and the update log.
        how_to = ROOT / 'docs/how-to/let-agents-use-docker.md'
        self.assertTrue(how_to.is_file())
        text = how_to.read_text()
        for needle in ('DOCKER_FOR_AGENTS=on', 'make up', 'docker volume rm', 'testcontainers',
                       '/stack-ca.d/', 'agent-mounts.yaml', 'not approved in time',
                       # The final review: the Bash limit, the root rule, the wrapper, what is left.
                       '880', 'Root never touches the repositories', 'no-new-privileges',
                       # Fix wave 2: no copies into repo containers, the hardened wrapper.
                       'security.capability', 'copies there directly', '/etc/docker-agent',
                       'docker login', 'BUILDX_CONFIG', 'dial-stdio', '--cidfile', 'DOCKER_BIND_ROOTS',
                       'first in `PATH`',
                       '/usr/local/bin/docker', 'Docker for the agents is off', 'dind-egress',
                       'docker load', 'docker network connect', 'network-host',
                       # Fix wave 3: compose projects, local sources, what stays open.
                       'provider', '`--ssh`', 'env_file', 'compose watch', 'docker compose config',
                       'symlink swap', '.git/hooks', 'redirection', 'PATH folder',
                       # Fix wave 3, round 2: include/extends, the race, input redirection.
                       '`include:`', '`extends:` with `file:`', 'not supported for the agents', 'provider again',
                       'docker load < file', 'except `ls` and `version`',
                       # Fix wave 3, round 3: COMPOSE_* settings.
                       '`COMPOSE_*` settings', 'not supported for the agents (use `-f`)',
                       # Fix wave 3, round 4: compose asks in Claude first.
                       'Bash(docker compose:*)', 'asks in Claude first', 'extra layer', '`COMPOSE_BAKE`',
                       # Fix wave 3, round 5: the PreToolUse hook, auto mode, bypassPermissions, PWD.
                       'stack-docker-ask-hook', 'also in auto mode', '`bypassPermissions`',
                       'default project name'):
            self.assertIn(needle, text)
        spec = (ROOT / 'notes/superpowers/specs/2026-12-02-docker-in-docker-design.md').read_text()
        for needle in ('provider', 'symlink swap', 'copies into containers that bind a repository are refused',
                       '`include:`', 'docker load < file', 'provider again', '`COMPOSE_*` settings',
                       'Bash(docker compose:*)', 'stack-docker-ask-hook', '`bypassPermissions`'):
            self.assertIn(needle, spec)
        self.assertIn('one daemon they all share', (ROOT / '.env.example').read_text())
        for path in ('docs/log.md', 'docs/architecture/security.md'):
            self.assertNotRegex((ROOT / path).read_text(), r'new container,? (and|or) exec\b(?! into a container it did not approve)', path)
        self.assertIn('](docs/how-to/let-agents-use-docker.md)', (ROOT / 'README.md').read_text())
        self.assertIn('](let-agents-use-docker.md)', (ROOT / 'docs/how-to/index.md').read_text())
        self.assertIn('](how-to/let-agents-use-docker.md)', (ROOT / 'docs/log.md').read_text())
        self.assertIn('docker-gate/', (ROOT / 'SECURITY.md').read_text())
        managed = (ROOT / 'agents/managed-CLAUDE.md').read_text()
        for needle in ('docker login', 'copy there directly', 'dot folders', '--ssh', 'provider', 'reads',
                       '`include:`', '`COMPOSE_*`', 'asks the user first', 'mentions compose'):
            self.assertIn(needle, managed)
        log = (ROOT / 'docs/log.md').read_text()
        self.assertNotIn('`--project-directory`, `COMPOSE_FILE` and the `compose.yaml`', log)
        self.assertNotIn('so no env file outside the repositories is read or printed', log)

    def test_agent_links_how_to_linked(self):
        # Links and ports are a way into the agents' containers: the how-to must say
        # how to use and switch them off, and be reachable from the README, the
        # how-to index, the update log and the security page.
        how_to = ROOT / 'docs/how-to/open-agent-links-and-ports.md'
        self.assertTrue(how_to.is_file())
        text = how_to.read_text()
        for needle in ('AGENT_PORTS=0', 'AGENT_PORT_BASE', 'BROKER_PUBLIC_URL', 'STACK_PORT_URLS',
                       '0.0.0.0', '5 MB', '15 seconds', 'stackctl serve', 'sandbox', 'one hour',
                       'TLS', 'dind', 'relative'):
            self.assertIn(needle, text)
        self.assertIn('](docs/how-to/open-agent-links-and-ports.md)', (ROOT / 'README.md').read_text())
        self.assertIn('](open-agent-links-and-ports.md)', (ROOT / 'docs/how-to/index.md').read_text())
        self.assertIn('](how-to/open-agent-links-and-ports.md)', (ROOT / 'docs/log.md').read_text())
        security = (ROOT / 'docs/architecture/security.md').read_text()
        for needle in ('AGENT_PORTS=0', 'network access', 'open-agent-links-and-ports.md'):
            self.assertIn(needle, security)


class SpeechSwitchTests(unittest.TestCase):
    """SPEECH_TO_TEXT=on adds whisper (compose.speech.yaml), reachable by the
    broker only; off, it is not in COMPOSE_FILE."""

    def configure(self, tmp, env_text):
        env = Path(tmp) / '.env'
        env.write_text(env_text + f'LOCAL_REPOS_DIR={tmp}/local\n')
        out = subprocess.run(['python3', str(ROOT / 'scripts/agents-config.py'), str(env)], check=True, capture_output=True, text=True)
        files = next(l.split('=', 1)[1] for l in env.read_text().splitlines() if l.startswith('COMPOSE_FILE='))
        return files, out.stderr

    def test_switch(self):
        with tempfile.TemporaryDirectory() as tmp:
            self.assertEqual(self.configure(tmp, 'USER_NAME=dev\nSPEECH_TO_TEXT=on\n')[0],
                             'compose.yaml:compose.agents.yaml:compose.speech.yaml')
        with tempfile.TemporaryDirectory() as tmp:
            self.assertEqual(self.configure(tmp, 'USER_NAME=dev\nSPEECH_TO_TEXT=on\nDOCKER_FOR_AGENTS=on\n')[0],
                             'compose.yaml:compose.agents.yaml:compose.docker.yaml:compose.speech.yaml')
        with tempfile.TemporaryDirectory() as tmp:
            self.configure(tmp, 'USER_NAME=dev\nSPEECH_TO_TEXT=on\n')
            env = Path(tmp) / '.env'
            env.write_text(env.read_text().replace('SPEECH_TO_TEXT=on', 'SPEECH_TO_TEXT=off'))
            out = subprocess.run(['python3', str(ROOT / 'scripts/agents-config.py'), str(env)], check=True, capture_output=True, text=True)
            self.assertNotIn('compose.speech.yaml', env.read_text())
        with tempfile.TemporaryDirectory() as tmp:
            files, err = self.configure(tmp, 'USER_NAME=dev\nSPEECH_TO_TEXT=yes\n')
            self.assertNotIn('compose.speech.yaml', files)
            self.assertIn('SPEECH_TO_TEXT=yes is neither on nor off', err)

    def test_whisper_reaches_only_the_broker(self):
        text = (ROOT / 'compose.speech.yaml').read_text()
        whisper = text[text.index('  whisper:'):text.index('  session-broker:')]
        self.assertIn('networks: [speech-net]', whisper)
        self.assertNotIn('ports:', whisper)
        self.assertIn('read_only: true', whisper)
        self.assertIn('cap_drop: [ALL]', whisper)
        self.assertIn('WHISPER_URL: http://whisper:8080', text)
        self.assertRegex(text, r'speech-net:\n    driver: bridge\n    internal: true')
        self.assertIn('SPEECH_TO_TEXT=off', (ROOT / '.env.example').read_text())

    def test_whisper_image_is_pinned_and_checked(self):
        df = (ROOT / 'whisper/Dockerfile').read_text()
        self.assertRegex(df, r'ARG WHISPER_COMMIT=[0-9a-f]{40}')
        self.assertIn('test "$(git rev-parse HEAD)" = "$WHISPER_COMMIT"', df)
        self.assertIn('sha256sum -c -', df)
        models = re.findall(r'^\s+([a-z0-9._-]+)\)\s+sum=([0-9a-f]{64}) ;;', df, re.M)
        self.assertIn('large-v3-turbo-q5_0', dict(models))
        self.assertIn('ARG WHISPER_MODEL=small', df)
        self.assertIn('USER 65532:65532', df)


class IosDeviceTests(unittest.TestCase):
    """IOS_DEVICE=on adds xtools-mcp (compose.ios.yaml) with the agents' folders
    and switches the xtools entry of the MCP list on; off, both go again."""

    def config_module(self):
        spec = importlib.util.spec_from_file_location('agents_config', ROOT / 'scripts/agents-config.py')
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        return module

    def configure(self, tmp, env_text):
        env = Path(tmp) / '.env'
        env.write_text(env_text + f'LOCAL_REPOS_DIR={tmp}/local\n')
        out = subprocess.run(['python3', str(ROOT / 'scripts/agents-config.py'), str(env)], check=True, capture_output=True, text=True)
        files = next(l.split('=', 1)[1] for l in env.read_text().splitlines() if l.startswith('COMPOSE_FILE='))
        return files, out.stderr

    def test_switch(self):
        with tempfile.TemporaryDirectory() as tmp:
            files, err = self.configure(tmp, 'USER_NAME=dev\nIOS_DEVICE=on\n')
            self.assertEqual(files, 'compose.yaml:compose.agents.yaml:compose.ios.yaml')
            self.assertIn('config/xtools-mcp.json is missing', err)
        with tempfile.TemporaryDirectory() as tmp:
            self.assertEqual(self.configure(tmp, 'USER_NAME=dev\nIOS_DEVICE=on\nSPEECH_TO_TEXT=on\nDOCKER_FOR_AGENTS=on\n')[0],
                             'compose.yaml:compose.agents.yaml:compose.docker.yaml:compose.speech.yaml:compose.ios.yaml')
        with tempfile.TemporaryDirectory() as tmp:
            self.configure(tmp, 'USER_NAME=dev\nIOS_DEVICE=on\n')
            env = Path(tmp) / '.env'
            env.write_text(env.read_text().replace('IOS_DEVICE=on', 'IOS_DEVICE=off'))
            subprocess.run(['python3', str(ROOT / 'scripts/agents-config.py'), str(env)], check=True, capture_output=True)
            self.assertNotIn('compose.ios.yaml', env.read_text())
        with tempfile.TemporaryDirectory() as tmp:
            files, err = self.configure(tmp, 'USER_NAME=dev\nIOS_DEVICE=yes\n')
            self.assertNotIn('compose.ios.yaml', files)
            self.assertIn('IOS_DEVICE=yes is neither on nor off', err)

    def test_order_is_kept_with_an_override(self):
        cfg = self.config_module()
        self.assertEqual(cfg.compose_files('compose.yaml:compose.agents.yaml:compose.override.yaml', ROOT, speech=True, ios=True),
                         'compose.yaml:compose.agents.yaml:compose.speech.yaml:compose.ios.yaml:compose.override.yaml')
        self.assertEqual(cfg.compose_files('compose.yaml:compose.agents.yaml:compose.ios.yaml', ROOT, docker=True, ios=True),
                         'compose.yaml:compose.agents.yaml:compose.docker.yaml:compose.ios.yaml')

    def test_xtools_gets_the_agents_folders(self):
        mounts = f'- type: bind\n  source: {ROOT}/docs\n  target: /home/dev/src/extra\n'
        compose, _ = generated_stack('USER_NAME=dev\nIOS_DEVICE=on\n', mounts)
        svc = compose['services']['xtools-mcp']
        targets = [v['target'] if isinstance(v, dict) else v.split(':')[1] for v in svc['volumes']]
        self.assertIn('/run/host-usbmuxd', targets)
        self.assertNotIn('/var/run/usbmuxd', targets)
        self.assertEqual(svc['environment']['USBMUXD_SOCKET_ADDRESS'], 'UNIX:///run/host-usbmuxd/usbmuxd')
        self.assertIn('/etc/xtools-mcp/config.json', targets)
        self.assertIn('/home/dev/src/extra', targets)
        self.assertEqual(svc['networks'], ['mcp-net'])
        self.assertNotIn('ports', svc)
        self.assertEqual(svc['cap_drop'], ['ALL'])
        self.assertEqual(svc['environment']['XTOOLS_MCP_TOKEN'], '${MCP_GATEWAY_KEY:?Set MCP_GATEWAY_KEY}')
        compose, _ = generated_stack('USER_NAME=dev\n', mounts)
        self.assertNotIn('xtools-mcp', compose['services'])

    def test_mcp_entry_follows_the_switch(self):
        cfg = self.config_module()
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / 'config').mkdir()
            default = (ROOT / 'config/mcp-servers.default.json').read_text()
            (root / 'config/mcp-servers.default.json').write_text(default)
            mine = root / 'config/mcp-servers.json'
            self.assertEqual(cfg.switch_ios_mcp(root, False), '')
            self.assertFalse(mine.exists())
            self.assertEqual(cfg.switch_ios_mcp(root, True), 'written')
            servers = {s['name']: s for s in json.loads(mine.read_text())['servers']}
            self.assertTrue(servers['xtools']['enabled'])
            self.assertEqual(len(servers), len(json.loads(default)['servers']))
            self.assertEqual(cfg.switch_ios_mcp(root, True), '')
            self.assertEqual(cfg.switch_ios_mcp(root, False), 'off')
            self.assertFalse({s['name']: s for s in json.loads(mine.read_text())['servers']}['xtools']['enabled'])
            # The user's own changes stay: a changed entry is not switched off.
            data = json.loads(mine.read_text())
            entry = next(s for s in data['servers'] if s['name'] == 'xtools')
            entry.update(enabled=True, config={**entry['config'], 'url': 'http://elsewhere:8766/mcp'})
            mine.write_text(json.dumps(data))
            self.assertEqual(cfg.switch_ios_mcp(root, False), '')
            # An install whose list predates the entry gets it added.
            data['servers'] = [s for s in data['servers'] if s['name'] != 'xtools']
            mine.write_text(json.dumps(data))
            self.assertEqual(cfg.switch_ios_mcp(root, True), 'on')
            self.assertIn('xtools', {s['name'] for s in json.loads(mine.read_text())['servers']})

    def test_shipped_files(self):
        servers = {s['name']: s for s in json.loads((ROOT / 'config/mcp-servers.default.json').read_text())['servers']}
        self.assertFalse(servers['xtools']['enabled'])
        self.assertEqual(servers['xtools']['config']['url'], 'http://xtools-mcp:8766/mcp')
        self.assertIn('IOS_DEVICE=off', (ROOT / '.env.example').read_text())
        self.assertIn('config/xtools-mcp.json', (ROOT / '.gitignore').read_text().splitlines())
        json.loads((ROOT / 'config/xtools-mcp.example.json').read_text())
        df = (ROOT / 'xtools-mcp/Dockerfile').read_text()
        self.assertRegex(df, r'FROM ghcr\.io/dateo/xtools-mcp:\d+\.\d+\.\d+@sha256:[0-9a-f]{64}')


if __name__ == '__main__':
    unittest.main(verbosity=2)


class PheiTests(unittest.TestCase):
    """phei runs beside the broker, reachable only inside the stack; agents get
    its binary and their own token, but nothing that changes how they work yet."""

    def compose(self):
        try:
            import yaml
        except ImportError:
            self.skipTest('PyYAML not installed')
        return yaml.safe_load((ROOT / 'compose.yaml').read_text())

    def test_phei_service_is_internal_with_its_own_state(self):
        compose = self.compose()
        phei = compose['services']['phei']
        self.assertEqual(phei['image'], 'local/phei:latest')
        self.assertIn('PHEI_SRC', phei['build']['context'])
        self.assertNotIn('ports', phei)
        self.assertEqual(phei['networks'], ['mcp-net', 'local-net'])  # local-net: the local agents
        self.assertIn('phei_state:/var/lib/phei', phei['volumes'])
        config = [m for m in phei['volumes'] if isinstance(m, dict) and m.get('target') == '/etc/phei/phei.yaml']
        self.assertEqual(len(config), 1)
        self.assertTrue(config[0]['read_only'])
        # A missing config must fail loudly, not turn into an empty directory.
        self.assertFalse(config[0]['bind']['create_host_path'])
        self.assertIn('phei_state', compose['volumes'])

    def test_agents_know_phei_under_their_own_name_and_token(self):
        compose, _ = generated_stack('USER_NAME=dev\nAGENT_COUNT=6\n')
        local = compose['services']['claude-local-1']['environment']
        self.assertEqual((local['PHEI_AGENT'], local['PHEI_TOKEN']), ('claude-local-1', '${PHEI_TOKEN_LOCAL_1:-}'))
        for i in range(1, 7):
            env = compose['services'][f'claude-{i}']['environment']
            self.assertEqual(env['PHEI_URL'], 'http://phei:7777')
            self.assertEqual(env['PHEI_AGENT'], f'claude-{i}')
            self.assertEqual(env['PHEI_TOKEN'], f'${{PHEI_TOKEN_{i}:-}}')

    def test_broker_reads_phei_with_its_own_token(self):
        env = self.compose()['services']['session-broker']['environment']
        self.assertEqual(env['PHEI_URL'], 'http://phei:7777')
        self.assertEqual(env['PHEI_TOKEN'], '${PHEI_BROKER_TOKEN:-}')

    def test_oidc_settings_reach_only_the_broker(self):
        compose = self.compose()
        keys = ['BROKER_OIDC_ISSUER', 'BROKER_OIDC_CLIENT_ID', 'BROKER_OIDC_CLIENT_SECRET', 'BROKER_OIDC_REDIRECT_URL',
                'BROKER_OIDC_ALLOW_EMAILS', 'BROKER_OIDC_ALLOW_GROUPS', 'BROKER_OIDC_ALLOW_ROLES', 'BROKER_OIDC_ONLY', 'BROKER_OIDC_SESSION_HOURS', 'BROKER_OIDC_SCOPES',
                'BROKER_OIDC_APP_REDIRECT']
        env = compose['services']['session-broker']['environment']
        example = (ROOT / '.env.example').read_text()
        for key in keys:
            self.assertTrue(env[key].startswith(f'${{{key}:-'), key)
            self.assertIn(f'\n{key}=', example)
        for name, service in compose['services'].items():
            if name != 'session-broker':
                self.assertNotIn('BROKER_OIDC_CLIENT_SECRET', str(service.get('environment', {})), name)

    def test_apns_settings_reach_only_the_broker_and_default_to_off(self):
        compose = self.compose()
        broker = compose['services']['session-broker']
        keys = ['BROKER_APNS_KEY_FILE', 'BROKER_APNS_KEY_ID', 'BROKER_APNS_TEAM_ID', 'BROKER_APNS_TOPIC']
        example = (ROOT / '.env.example').read_text()
        for key in keys:
            self.assertEqual(broker['environment'][key], f'${{{key}:-}}', key)
            self.assertIn(f'\n{key}=', example)
        for name, service in compose['services'].items():
            if name != 'session-broker':
                self.assertNotIn('BROKER_APNS', str(service.get('environment', {})), name)
        # Registered devices survive a redeploy in the broker's own volume.
        self.assertEqual(broker['environment']['BROKER_STATE_DIR'], '/var/lib/session-broker')
        self.assertIn('broker_state:/var/lib/session-broker', broker['volumes'])
        self.assertIn('broker_state', compose['volumes'])

    def test_agent_image_carries_the_phei_binary(self):
        compose = self.compose()
        contexts = compose['x-agent']['build']['additional_contexts']
        self.assertEqual(contexts['phei'], 'service:phei')
        dockerfile = (ROOT / 'agents/Dockerfile').read_text()
        self.assertIn('COPY --from=phei /usr/local/bin/phei /usr/local/bin/phei', dockerfile)

    def test_config_is_generated_and_kept_out_of_git(self):
        self.assertIn('phei/phei.yaml', (ROOT / '.gitignore').read_text().splitlines())
        try:
            import yaml
        except ImportError:
            self.skipTest('PyYAML not installed')
        import hashlib
        with tempfile.TemporaryDirectory() as tmp:
            env = Path(tmp) / '.env'
            # Three agents; PHEI_TOKEN_9 is of an agent removed since: still accepted.
            env.write_text('USER_NAME=dev\nAGENT_COUNT=3\nPHEI_TOKEN_2=phei_kept\nPHEI_TOKEN_9=phei_old\n')
            out = Path(tmp) / 'phei' / 'phei.yaml'
            clean = {k: v for k, v in os.environ.items() if k not in ('PHEI_SRC', 'PHEI_SECRET_ENV')}
            run = lambda: subprocess.run(['python3', str(ROOT / 'scripts/phei-config.py'), str(env), str(out)],
                                         capture_output=True, text=True, check=True, env=clean)
            run()
            values = dict(l.split('=', 1) for l in env.read_text().splitlines() if '=' in l)
            # Missing tokens and the secret are made; an existing token is kept.
            self.assertEqual(values['PHEI_TOKEN_2'], 'phei_kept')
            for key in ['PHEI_SECRET', 'PHEI_BROKER_TOKEN'] + [f'PHEI_TOKEN_{i}' for i in range(1, 4)]:
                self.assertTrue(values[key], key)
            self.assertNotIn('PHEI_TOKEN_4', values)
            config = yaml.safe_load(out.read_text())
            self.assertEqual(config['listen'], '0.0.0.0:7777')
            self.assertEqual(config['secret'], values['PHEI_SECRET'])
            self.assertEqual(config['state_file'], '/var/lib/phei/phei.db')
            (user,) = config['users']
            self.assertEqual(user['id'], 'dev')
            want = sorted(hashlib.sha256(values[k].encode()).hexdigest()
                          for k in [f'PHEI_TOKEN_{i}' for i in (1, 2, 3, 9)] + ['PHEI_TOKEN_LOCAL_1'])
            self.assertEqual(sorted(user['token_sha256']), want)
            self.assertNotIn('phei_kept', out.read_text())
            # Running again changes nothing.
            before = (env.read_text(), out.read_text())
            run()
            self.assertEqual(before, (env.read_text(), out.read_text()))


    def test_secret_stays_out_of_the_file_when_phei_reads_it_from_env(self):
        try:
            import yaml
        except ImportError:
            self.skipTest('PyYAML not installed')
        clean = {k: v for k, v in os.environ.items() if k not in ('PHEI_SRC', 'PHEI_SECRET_ENV')}
        with tempfile.TemporaryDirectory() as tmp:
            tmp = Path(tmp)
            src = tmp / 'phei-src' / 'internal' / 'config'
            src.mkdir(parents=True)
            # phei main: secret only (client_secret_env is the OIDC one).
            (src / 'config.go').write_text('\tSecret string `yaml:"secret"`\n\tX string `yaml:"client_secret_env"`\n')
            env = tmp / '.env'
            out = tmp / 'phei' / 'phei.yaml'

            def config(env_text):
                env.write_text('USER_NAME=dev\nPHEI_SECRET=s3cr3t-value\n' + env_text)
                subprocess.run(['python3', str(ROOT / 'scripts/phei-config.py'), str(env), str(out)],
                               capture_output=True, text=True, check=True, env=clean)
                return out.read_text()

            # A phei without secret_env, a git URL (unknown) or no phei: inline, as before.
            for env_text in ('PHEI_SRC=./phei-src\n', 'PHEI_SRC=https://github.com/dateo/phei.git\n', ''):
                text = config(env_text)
                self.assertEqual(yaml.safe_load(text)['secret'], 's3cr3t-value', env_text)
                self.assertNotIn('secret_env', text)
            # A phei that knows secret_env: the value never reaches the 0644 file.
            (src / 'config.go').write_text('\tSecretEnv string `yaml:"secret_env"`\n')
            for env_text in ('PHEI_SRC=./phei-src\n', 'PHEI_SRC=https://x/phei.git\nPHEI_SECRET_ENV=on\n'):
                text = config(env_text)
                self.assertNotIn('s3cr3t-value', text, env_text)
                parsed = yaml.safe_load(text)
                self.assertEqual(parsed['secret_env'], 'PHEI_SECRET')
                self.assertNotIn('secret', parsed)
            # off wins over detection.
            self.assertIn('s3cr3t-value', config('PHEI_SRC=./phei-src\nPHEI_SECRET_ENV=off\n'))

    def test_only_phei_gets_its_secret(self):
        services = self.compose()['services']
        self.assertEqual(services['phei']['environment']['PHEI_SECRET'], '${PHEI_SECRET:-}')
        for name, service in services.items():
            if name != 'phei':
                self.assertNotIn('PHEI_SECRET', service.get('environment') or {}, name)

class PheiChannelsTests(unittest.TestCase):
    """phei/channels.yaml (the user's channels) is merged into phei/phei.yaml by
    phei-config.py, so setup never drops it; phei/phei.env holds their secrets."""

    CHANNELS = (
        'drivers:\n'
        '  matrix:\n'
        '    homeserver: https://matrix.example.org\n'
        '    access_token_env: PHEI_MATRIX_TOKEN\n'
        'addresses:\n'
        '  matrix: "@dev:example.org"\n'
        'routes:\n'
        '  - driver: inbox\n'
        '  - driver: matrix\n'
        '    events: [ask]\n'
    )

    def config(self, channels=None, runs=1):
        try:
            import yaml
        except ImportError:
            self.skipTest('PyYAML not installed')
        with tempfile.TemporaryDirectory() as tmp:
            env = Path(tmp) / '.env'
            env.write_text('USER_NAME=dev\n')
            out = Path(tmp) / 'phei' / 'phei.yaml'
            out.parent.mkdir()
            if channels is not None:
                (out.parent / 'channels.yaml').write_text(channels)
            texts = []
            for _ in range(runs):
                subprocess.run(['python3', str(ROOT / 'scripts/phei-config.py'), str(env), str(out)],
                               capture_output=True, text=True, check=True)
                texts.append(out.read_text())
            return yaml.safe_load(texts[-1]), texts

    def test_channels_are_merged_into_the_config(self):
        config, texts = self.config(self.CHANNELS, runs=2)
        self.assertEqual(config['drivers']['matrix']['homeserver'], 'https://matrix.example.org')
        (user,) = config['users']
        self.assertEqual(user['addresses'], {'matrix': '@dev:example.org'})
        self.assertEqual(user['routes'], [{'driver': 'inbox'}, {'driver': 'matrix', 'events': ['ask']}])
        self.assertEqual(len(user['token_sha256']), 3)  # claude-1, claude-2 and claude-local-1 (the defaults)
        self.assertEqual(texts[0], texts[1])

    def test_channels_without_routes_keep_the_inbox_route(self):
        config, _ = self.config('drivers:\n  mail:\n    from: "phei <phei@example.org>"\n')
        self.assertIn('mail', config['drivers'])
        self.assertEqual(config['users'][0]['routes'], [{'driver': 'inbox'}])

    def test_no_channels_file_gives_todays_config(self):
        config, _ = self.config()
        self.assertNotIn('drivers', config)
        self.assertEqual(config['users'][0]['routes'], [{'driver': 'inbox'}])

    def run_script(self, channels):
        with tempfile.TemporaryDirectory() as tmp:
            env = Path(tmp) / '.env'
            env.write_text('USER_NAME=dev\n')
            out = Path(tmp) / 'phei' / 'phei.yaml'
            out.parent.mkdir()
            out.write_text('previous\n')
            (out.parent / 'channels.yaml').write_bytes(channels.encode())
            r = subprocess.run(['python3', str(ROOT / 'scripts/phei-config.py'), str(env), str(out)],
                               capture_output=True, text=True)
            return r, out.read_text()

    def test_a_repeated_section_stops_instead_of_dropping_channels(self):
        twice = self.CHANNELS + 'drivers:\n  mail:\n    from: x\n'
        r, out = self.run_script(twice)
        self.assertNotEqual(r.returncode, 0)
        self.assertIn('drivers', r.stderr)
        self.assertEqual(out, 'previous\n')  # the old config stays

    def test_lines_the_merge_cannot_place_stop_it(self):
        for bad in ('addresses:\n  mail: a@b\nroutes: [{driver: inbox}]\n',  # inline value
                    'routes: []\n', '"routes":\n  - driver: inbox\n', 'my-notes:\n  x: 1\n'):
            r, out = self.run_script(bad)
            self.assertNotEqual(r.returncode, 0, bad)
            self.assertEqual(out, 'previous\n', bad)

    def test_a_byte_order_mark_is_ignored(self):
        config, _ = self.config('\ufeff' + self.CHANNELS)
        self.assertIn('matrix', config['drivers'])

    def test_broker_token_is_phei_admin(self):
        import hashlib
        try:
            import yaml
        except ImportError:
            self.skipTest('PyYAML not installed')
        with tempfile.TemporaryDirectory() as tmp:
            env = Path(tmp) / '.env'
            env.write_text('USER_NAME=dev\n')
            out = Path(tmp) / 'phei' / 'phei.yaml'
            subprocess.run(['python3', str(ROOT / 'scripts/phei-config.py'), str(env), str(out)], capture_output=True, check=True)
            values = dict(l.split('=', 1) for l in env.read_text().splitlines() if '=' in l)
            (user,) = yaml.safe_load(out.read_text())['users']
            sha = lambda k: hashlib.sha256(values[k].encode()).hexdigest()
            # Only the broker (the web UI acting for the user) may change teams.
            self.assertEqual(user['admin_sha256'], [sha('PHEI_BROKER_TOKEN')])
            self.assertEqual(sorted(user['token_sha256']), sorted(sha(k) for k in ['PHEI_TOKEN_1', 'PHEI_TOKEN_2', 'PHEI_TOKEN_LOCAL_1']))

    def test_phei_spawns_through_the_broker_with_its_own_token(self):
        try:
            import yaml
        except ImportError:
            self.skipTest('PyYAML not installed')
        with tempfile.TemporaryDirectory() as tmp:
            env = Path(tmp) / '.env'
            env.write_text('USER_NAME=dev\n')
            out = Path(tmp) / 'phei' / 'phei.yaml'
            run = lambda: subprocess.run(['python3', str(ROOT / 'scripts/phei-config.py'), str(env), str(out)], capture_output=True, check=True)
            run()
            first = dict(l.split('=', 1) for l in env.read_text().splitlines() if '=' in l)['PHEI_SPAWN_TOKEN']
            run()
            self.assertEqual(env.read_text().count('PHEI_SPAWN_TOKEN='), 1)
            self.assertTrue(first)
            config = yaml.safe_load(out.read_text())
            self.assertEqual(config['spawner'], {'url': 'http://session-broker:8790/hook/spawn', 'token_env': 'PHEI_SPAWN_TOKEN'})
        compose = yaml.safe_load((ROOT / 'compose.yaml').read_text())
        self.assertEqual(compose['services']['phei']['environment']['PHEI_SPAWN_TOKEN'], '${PHEI_SPAWN_TOKEN:-}')
        self.assertEqual(compose['services']['session-broker']['environment']['PHEI_SPAWN_TOKEN'], '${PHEI_SPAWN_TOKEN:-}')
        compose, _ = generated_stack()
        for name in ('claude-1', 'claude-2', 'claude-local-1'):  # agents never hold it
            self.assertNotIn('PHEI_SPAWN_TOKEN', compose['services'][name]['environment'])

    def test_phei_gets_only_its_own_env_file(self):
        try:
            import yaml
        except ImportError:
            self.skipTest('PyYAML not installed')
        compose = yaml.safe_load((ROOT / 'compose.yaml').read_text())
        self.assertEqual(compose['services']['phei']['env_file'], [{'path': './phei/phei.env', 'required': False}])
        ignored = (ROOT / '.gitignore').read_text().splitlines()
        self.assertIn('phei/channels.yaml', ignored)
        self.assertIn('phei/phei.env', ignored)


class PheiAgentTests(unittest.TestCase):
    """Step 3b: agents talk to phei (MCP and hooks). The broker's hook also runs on
    permission prompts and AskUserQuestion, but answers them only when phei does
    not (placeholder build or no token), so one owner per prompt."""

    def bootstrap(self, existing=None, hostname='claude-1'):
        import shutil
        if not shutil.which('node'):
            self.skipTest('node not installed')
        with tempfile.TemporaryDirectory() as tmp:
            if existing is not None:
                (Path(tmp) / '.claude.json').write_text(json.dumps(existing))
            env = dict(os.environ, HOME=tmp, STACK_AGENT_NAME=hostname, CGC_MCP_URL='x', GRAPHIFY_MCP_URL='y')
            subprocess.run(['node', str(ROOT / 'agents/bootstrap.mjs')], env=env, check=True, capture_output=True)
            return json.loads((Path(tmp) / '.claude.json').read_text())['mcpServers']

    def test_bootstrap_registers_phei_not_stack(self):
        mcps = self.bootstrap()
        self.assertNotIn('stack', mcps)
        self.assertEqual(mcps['phei'], {'type': 'http', 'url': 'http://phei:7777/mcp', 'headersHelper': 'exec phei mcp-headers', 'headers': {
            'Authorization': 'Bearer ${PHEI_TOKEN}', 'X-Phei-Agent': '${PHEI_AGENT}'}})

    def test_bootstrap_adds_the_headers_helper_to_the_earlier_phei_entry(self):
        earlier = {'type': 'http', 'url': 'http://phei:7777/mcp', 'headers': {
            'Authorization': 'Bearer ${PHEI_TOKEN}', 'X-Phei-Agent': '${PHEI_AGENT}'}}
        self.assertEqual(self.bootstrap({'mcpServers': {'phei': earlier}})['phei']['headersHelper'], 'exec phei mcp-headers')

    def test_bootstrap_puts_exec_before_an_earlier_helper(self):
        # Without exec, sh -c stays the helper's parent and phei links the MCP
        # connection to that sh, not to the Claude process its hooks name.
        earlier = {'type': 'http', 'url': 'http://phei:7777/mcp', 'headersHelper': 'phei mcp-headers', 'headers': {
            'Authorization': 'Bearer other'}}
        browser = {'type': 'http', 'url': 'http://example.org/mcp', 'headersHelper': 'phei mcp-headers'}
        mcps = self.bootstrap({'mcpServers': {'phei': earlier, 'mine': browser}})
        self.assertEqual(mcps['phei']['headersHelper'], 'exec phei mcp-headers')
        self.assertEqual(mcps['phei']['headers'], {'Authorization': 'Bearer other'})  # the user's change stays
        self.assertEqual(mcps['mine']['headersHelper'], 'exec phei mcp-headers')

    def test_phei_commands_replace_their_shell(self):
        # Claude Code runs hooks and headersHelper through sh -c (dash), which
        # stays the parent: only exec makes phei see the Claude process.
        hooks = json.loads((ROOT / 'agents/managed-settings.json').read_text())['hooks']
        cmds = [h['command'] for entries in hooks.values() for e in entries for h in e['hooks'] if 'phei' in h['command']]
        self.assertTrue(cmds)
        self.assertTrue(all(c.startswith('exec phei ') for c in cmds), cmds)
        for name in ('config/mcp-servers.default.json', 'agents/bootstrap.mjs', 'scripts/agents-config.py'):
            text = (ROOT / name).read_text()
            # Only the migrations still compare with the old value.
            self.assertNotRegex(text, r"""headersHelper['"]?: *['"]phei mcp-headers""", name)

    def test_agents_config_puts_exec_before_phei_mcp_headers(self):
        spec = importlib.util.spec_from_file_location('agents_config', ROOT / 'scripts/agents-config.py')
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        with tempfile.TemporaryDirectory() as tmp:
            (Path(tmp) / 'config').mkdir()
            path = Path(tmp) / 'config/mcp-servers.json'
            path.write_text(json.dumps({'servers': [
                {'name': 'phei', 'config': {'type': 'http', 'headersHelper': 'phei mcp-headers'}},
                {'name': 'x', 'config': {'type': 'http', 'headersHelper': 'my-helper'}}]}))
            self.assertEqual(mod.exec_header_helpers(Path(tmp)), ['phei'])
            servers = json.loads(path.read_text())['servers']
            self.assertEqual([s['config']['headersHelper'] for s in servers], ['exec phei mcp-headers', 'my-helper'])
            self.assertEqual(mod.exec_header_helpers(Path(tmp)), [])

    def test_stack_mcp_list_links_phei_mcp_to_the_hook_session(self):
        servers = {s['name']: s for s in json.loads((ROOT / 'config/mcp-servers.default.json').read_text())['servers']}
        self.assertEqual(servers['phei']['config']['headersHelper'], 'exec phei mcp-headers')

    def test_bootstrap_shared_local_agent_skips_onboarding_with_the_stack_list(self):
        import shutil
        if not shutil.which('node'):
            self.skipTest('node not installed')
        with tempfile.TemporaryDirectory() as tmp:
            (Path(tmp) / '.claude.json').write_text(json.dumps({'mcpServers': {'gitlab': {'type': 'http'}}}))
            (Path(tmp) / 'list.json').write_text('{}')
            env = dict(os.environ, HOME=tmp, STACK_MCP_FILE=str(Path(tmp) / 'list.json'),
                       STACK_LOCAL_MODEL='1', STACK_LOCAL_ACCESS='shared')
            subprocess.run(['node', str(ROOT / 'agents/bootstrap.mjs')], env=env, check=True, capture_output=True)
            settings = json.loads((Path(tmp) / '.claude.json').read_text())
        self.assertIs(settings['hasCompletedOnboarding'], True)
        self.assertEqual(sorted(settings['mcpServers']), ['gitlab'])  # the relay owns the list

    def test_bootstrap_local_registers_only_phei_and_marathon(self):
        import shutil
        if not shutil.which('node'):
            self.skipTest('node not installed')
        with tempfile.TemporaryDirectory() as tmp:
            (Path(tmp) / '.claude.json').write_text(json.dumps({'mcpServers': {
                'playwright': {'type': 'http', 'url': 'http://playwright-mcp:8931/mcp'}, 'mine': {'type': 'stdio', 'command': 'x'}}}))
            env = dict(os.environ, HOME=tmp, STACK_AGENT_NAME='claude-local-1', STACK_LOCAL_MODEL='1')
            subprocess.run(['node', str(ROOT / 'agents/bootstrap.mjs')], env=env, check=True, capture_output=True)
            settings = json.loads((Path(tmp) / '.claude.json').read_text())
        # Managed entries other than phei go (they cannot be reached anyway); the user's own stay.
        # marathon (report_turn) runs inside the agent, so it needs no network.
        self.assertEqual(sorted(settings['mcpServers']), ['marathon', 'mine', 'phei'])
        self.assertIs(settings['hasCompletedOnboarding'], True)

    def test_bootstrap_replaces_the_old_stack_entry_but_keeps_edited_ones(self):
        old = {'type': 'http', 'url': 'http://session-broker:8790/mcp',
               'headers': {'Authorization': 'Bearer ${MCP_GATEWAY_KEY}', 'X-Agent': 'claude-1'}}
        mcps = self.bootstrap({'mcpServers': {'stack': old}})
        self.assertNotIn('stack', mcps)
        self.assertIn('phei', mcps)
        edited = dict(old, url='http://elsewhere:1/mcp')
        self.assertEqual(self.bootstrap({'mcpServers': {'stack': edited}})['stack'], edited)

    def test_bootstrap_sends_the_hook_token_to_the_broker(self):
        gw = {'Authorization': 'Bearer ${MCP_GATEWAY_KEY}'}
        earlier = {'type': 'http', 'url': 'http://session-broker:8790/browser/playwright/mcp', 'headers': gw,
                   'headersHelper': 'exec phei mcp-headers'}
        mcps = self.bootstrap({'mcpServers': {'playwright': earlier}})
        for name in ('playwright', 'chrome-devtools'):
            self.assertEqual(mcps[name]['headers'], {'Authorization': 'Bearer ${BROKER_HOOK_TOKEN}'}, name)
        self.assertEqual(mcps['gitlab']['headers'], gw)  # a bridge: still the gateway key

    def hooks(self):
        return json.loads((ROOT / 'agents/managed-settings.json').read_text())['hooks']

    @staticmethod
    def commands(entries):
        return [' '.join([h['command']] + h.get('args', [])) for e in entries for h in e['hooks']]

    def test_permission_prompts_and_questions_go_to_phei_and_the_inbox(self):
        hooks = self.hooks()
        self.assertEqual(self.commands(hooks['PermissionRequest']), ['stack-inbox-hook', 'exec phei hook --wait 55m'])
        for h in hooks['PermissionRequest'][0]['hooks']:
            self.assertEqual(h['timeout'], 3600)
        # The inbox waits on AskUserQuestion before the terminal shows it; phei
        # takes it through PermissionRequest.
        ask = [e for e in hooks['PreToolUse'] if e['matcher'] == 'AskUserQuestion']
        self.assertEqual(self.commands(ask), ['stack-inbox-hook'])
        self.assertEqual(ask[0]['hooks'][0]['timeout'], 3600)
        self.assertEqual(self.commands([e for e in hooks['PreToolUse'] if e['matcher'] == '*']), ['exec phei hook'])
        for event in ('SessionStart', 'PreCompact'):
            self.assertEqual(self.commands(hooks[event]), ['exec phei hook'], event)

    def test_broker_hooks_activity_finished_turns_and_the_relay(self):
        hooks = self.hooks()
        for event in ('PostToolUse', 'Stop', 'StopFailure', 'UserPromptSubmit', 'SessionEnd'):
            cmds = self.commands(hooks[event])
            self.assertIn('stack-inbox-hook', cmds, event)
            self.assertTrue(any(c.startswith('exec phei hook') for c in cmds), event)

    def test_inbox_hook_steps_aside_only_for_a_real_phei_with_a_token(self):
        spec = importlib.util.spec_from_file_location('inbox_hook', ROOT / 'agents/inbox-hook.py')
        hook = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(hook)
        with tempfile.TemporaryDirectory() as tmp:
            phei = Path(tmp) / 'phei'
            phei.write_bytes((ROOT / 'agents/phei-stub/phei').read_bytes())
            phei.chmod(0o755)
            env = {'PATH': tmp}
            with unittest.mock.patch.dict(os.environ, env | {'PHEI_TOKEN': 'tok'}):
                self.assertFalse(hook.phei_owns_prompts(), 'placeholder')
            phei.write_bytes(b'\x7fELF' + b'\0' * 60)
            with unittest.mock.patch.dict(os.environ, env | {'PHEI_TOKEN': 'tok'}):
                self.assertTrue(hook.phei_owns_prompts(), 'phei with a token')
            with unittest.mock.patch.dict(os.environ, env | {'PHEI_TOKEN': ''}):
                self.assertFalse(hook.phei_owns_prompts(), 'phei without a token')

    def test_instructions_name_phei(self):
        text = (ROOT / 'agents/managed-CLAUDE.md').read_text()
        self.assertIn('The `phei` MCP server', text)
        self.assertNotIn('`stack` MCP server', text)


class RelayTitleTests(unittest.TestCase):
    """A first prompt that only sets up the team ("become team leader") names
    nothing: the session's title comes from the next prompt instead."""

    def relay(self):
        spec = importlib.util.spec_from_file_location('inbox_relay', ROOT / 'agents/inbox-relay.py')
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        return mod

    def transcript(self, tmp, prompts, ai_title='Becoming team leader', custom=''):
        sid = 'ee45932d-9d3f-4791-a314-d9750cede49e'
        lines = []
        for p in prompts:
            lines.append({'type': 'user', 'sessionId': sid, 'message': {'role': 'user', 'content': p}})
            lines.append({'type': 'ai-title', 'aiTitle': ai_title, 'sessionId': sid})
        if custom:
            lines.append({'type': 'custom-title', 'customTitle': custom, 'sessionId': sid})
        path = Path(tmp) / f'{sid}.jsonl'
        path.write_text(''.join(json.dumps(l, separators=(',', ':')) + '\n' for l in lines))  # compact, as Claude Code writes
        return path, sid

    def test_team_setup_prompt_gives_way_to_the_next(self):
        mod = self.relay()
        with tempfile.TemporaryDirectory() as tmp:
            path, sid = self.transcript(tmp, ['become team leader',
                                              'check if https://github.com/cloudflare/security-audit-skill would be a good extension?',
                                              'so would it make sense then to add it to our code reviews?'])
            self.assertEqual(mod.scan_transcript(str(path))['title'],
                             'check if https://github.com/cloudflare/security-audit-skill would be a good extension?')
            mod.scan_usage(str(path), 0)
            self.assertEqual(mod._titles[sid], 'check if https://github.com/cloudflare/security-audit-skill would be a good extension?')

    def test_until_the_next_prompt_the_ai_title_stays(self):
        mod = self.relay()
        with tempfile.TemporaryDirectory() as tmp:
            path, _ = self.transcript(tmp, ['Become the team leader'])
            self.assertEqual(mod.scan_transcript(str(path))['title'], 'Becoming team leader')

    def test_setup_prompts_are_recognised(self):
        mod = self.relay()
        for p in ('become team leader', 'Please become the team leader.', 'stay team lead', 'join team QA',
                  'join the team "QA Loop"', 'leave team QA', 'lead the team', 'take the lead of team QA'):
            self.assertTrue(mod.team_setup_prompt(p), p)
        for p in ('become familiar with the codebase and fix the login', 'join the two tables in the report',
                  'Fix the team page: leader badge missing', 'review the leader election code in phei'):
            self.assertFalse(mod.team_setup_prompt(p), p)

    def test_ordinary_first_prompt_and_custom_title_win(self):
        mod = self.relay()
        with tempfile.TemporaryDirectory() as tmp:
            path, _ = self.transcript(tmp, ['fix the login', 'and the logout'], ai_title='Fixing login')
            self.assertEqual(mod.scan_transcript(str(path))['title'], 'Fixing login')
        mod = self.relay()
        with tempfile.TemporaryDirectory() as tmp:
            path, _ = self.transcript(tmp, ['become team leader', 'check the MRs'], custom='My leader')
            self.assertEqual(mod.scan_transcript(str(path))['title'], 'My leader')


class RelayUsageTests(unittest.TestCase):
    """Deleting a session (its transcript) keeps its tokens and costs in the
    usage report, also after the relay restarts."""

    def relay(self, home):
        spec = importlib.util.spec_from_file_location('inbox_relay', ROOT / 'agents/inbox-relay.py')
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        mod.CLAUDE_DIR = str(Path(home) / '.claude')
        mod.USAGE_KEPT = str(Path(home) / '.claude' / 'stack-usage-kept.json')
        mod.plan_limits = lambda: {}
        mod.identity = lambda: {}
        return mod

    def write(self, home, sid, msg_id, out, ts):
        proj = Path(home) / '.claude' / 'projects' / '-w'
        proj.mkdir(parents=True, exist_ok=True)
        lines = [
            {'type': 'user', 'sessionId': sid, 'cwd': '/w', 'message': {'role': 'user', 'content': 'fix the login'}},
            {'type': 'ai-title', 'aiTitle': 'Fixing the login', 'sessionId': sid},
            {'type': 'assistant', 'sessionId': sid, 'cwd': '/w', 'timestamp': ts, 'requestId': 'r-' + msg_id,
             'message': {'id': msg_id, 'model': 'claude-opus-5-5', 'usage': {'input_tokens': 10, 'output_tokens': out}}},
        ]
        path = proj / f'{sid}.jsonl'
        path.write_text(''.join(json.dumps(l, separators=(',', ':')) + '\n' for l in lines))
        return path

    def outputs(self, report):
        return {(r[2], r[4]) for r in report['rows']}

    def test_deleted_session_keeps_its_usage(self):
        now = datetime.datetime.now(datetime.timezone.utc).isoformat()
        with tempfile.TemporaryDirectory() as home:
            mod = self.relay(home)
            a = self.write(home, 'a-1', 'm1', 100, now)
            self.write(home, 'b-2', 'm2', 200, now)
            first = mod.collect_usage()
            self.assertEqual(self.outputs(first), {('a-1', 100), ('b-2', 200)})
            a.unlink()  # the session is deleted
            after = mod.collect_usage()
            self.assertEqual(self.outputs(after), {('a-1', 100), ('b-2', 200)})
            self.assertEqual(after['sessions']['a-1'], {'title': 'Fixing the login', 'cwd': '/w'})
            # The relay restarts: the kept usage comes from its file.
            again = self.relay(home).collect_usage()
            self.assertEqual(self.outputs(again), {('a-1', 100), ('b-2', 200)})
            self.assertEqual(again['sessions']['a-1']['title'], 'Fixing the login')

    def test_kept_usage_leaves_with_the_window(self):
        with tempfile.TemporaryDirectory() as home:
            mod = self.relay(home)
            mod.keep_gone(set(), 0)
            mod._kept['msgs']['old'] = (int(time.time()) - 40 * 86400, 'claude-opus-5-5', 'z-9', 1, 1, 0, 0, 0)
            mod._kept['titles']['z-9'] = 'old one'
            report = mod.collect_usage()
            self.assertEqual(report['rows'], [])
            self.assertNotIn('z-9', mod._kept['titles'])


class RelayTeamTests(unittest.TestCase):
    """The relay starts a team session with PHEI_TEAM in Claude's environment."""

    def relay(self):
        spec = importlib.util.spec_from_file_location('inbox_relay', ROOT / 'agents/inbox-relay.py')
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        calls = []

        class Done:
            returncode, stdout, stderr = 0, '%9\n', ''

        def tmux(*args):
            calls.append(args)
            return Done()
        mod.tmux = tmux
        # The fake tmux never runs the window's command, which removes the
        # prompt file; keep those files out of /tmp.
        prompts = tempfile.TemporaryDirectory()
        self.addCleanup(prompts.cleanup)
        mod.PROMPT_DIR = prompts.name
        # Spawns trust their repository in Claude's config: never the real one.
        home = tempfile.TemporaryDirectory()
        self.addCleanup(home.cleanup)
        mod.CLAUDE_JSON = os.path.join(home.name, '.claude.json')
        Path(mod.CLAUDE_JSON).write_text('{"projects": {}}')
        return mod, calls

    def test_the_window_reads_and_removes_the_prompt_file(self):
        mod, calls = self.relay()
        with tempfile.TemporaryDirectory() as cwd:
            pane, err = mod.start_session(cwd, '-x "quoted"', '')
        self.assertIsNone(err)
        files = list(Path(mod.PROMPT_DIR).iterdir())
        self.assertEqual(len(files), 1)
        self.assertEqual(files[0].read_text(), '-x "quoted"')
        cmd = [c for c in calls if c[0] in ('new-window', 'new-session')][0][-1]
        self.assertIn('rm -f ' + shlex.quote(str(files[0])), cmd)

    def test_a_failed_window_removes_the_prompt_file(self):
        mod, calls = self.relay()

        class Fail:
            returncode, stdout, stderr = 1, '', 'no server'
        mod.tmux = lambda *a: Fail()
        made, mkstemp = [], tempfile.mkstemp

        def record(*a, **k):
            fd, path = mkstemp(*a, **k)
            made.append(path)
            return fd, path
        with tempfile.TemporaryDirectory() as cwd, unittest.mock.patch.object(mod.tempfile, 'mkstemp', record):
            pane, err = mod.start_session(cwd, 'Fix it', '')
        self.assertTrue(err)
        self.assertEqual(len(made), 1)
        self.assertFalse(os.path.exists(made[0]), 'the prompt file outlived the failed window')

    def test_start_session_sets_phei_team(self):
        mod, calls = self.relay()
        with tempfile.TemporaryDirectory() as cwd:
            pane, err = mod.start_session(cwd, '', '', 't_0123456789abcdef')
        self.assertIsNone(err)
        start = [c for c in calls if c[0] in ('new-window', 'new-session')][0]
        i = start.index('-e')
        self.assertEqual(start[i + 1], 'PHEI_TEAM=t_0123456789abcdef')

    def test_a_team_that_is_no_id_is_refused(self):
        mod, calls = self.relay()
        with tempfile.TemporaryDirectory() as cwd:
            pane, err = mod.start_session(cwd, '', '', 'shop; rm -rf /')
        self.assertTrue(err)
        self.assertEqual([c for c in calls if c[0] in ('new-window', 'new-session')], [])

    def test_start_options_reach_claudes_command_line(self):
        mod, calls = self.relay()
        with tempfile.TemporaryDirectory() as cwd:
            pane, err = mod.start_session(cwd, 'Fix it', '', options={'model': 'opus', 'permissionMode': 'plan', 'effort': 'high'})
            self.assertIsNone(err)
            cmd = [c for c in calls if c[0] in ('new-window', 'new-session')][0][-1]
            self.assertIn('claude --model opus --permission-mode plan --effort high -- "$p"', cmd)
            pane, err = mod.start_session(cwd, '', '', options={'model': 'claude-opus-5-5[1m]'})
            self.assertIsNone(err)
            cmd = [c for c in calls if c[0] in ('new-window', 'new-session')][-1][-1]
            self.assertTrue(cmd.startswith("claude --model 'claude-opus-5-5[1m]';"), cmd)

    def test_more_folders_become_add_dir_options(self):
        mod, calls = self.relay()
        with tempfile.TemporaryDirectory() as cwd, tempfile.TemporaryDirectory() as other:
            spaced = os.path.join(other, 'a b')
            os.mkdir(spaced)
            pane, err = mod.start_session(cwd, 'Go', '', options={'addDirs': [other, spaced]})
            self.assertIsNone(err)
            cmd = [c for c in calls if c[0] in ('new-window', 'new-session')][0][-1]
            self.assertIn('claude --add-dir %s --add-dir %s -- "$p"' % (shlex.quote(other), shlex.quote(spaced)), cmd)
            for bad in (['relative'], [other + '/../etc'], ['/nowhere/at/all'], [other + '\nrm -rf /'], 'not-a-list'):
                pane, err = mod.start_session(cwd, 'x', '', options={'addDirs': bad})
                self.assertTrue(err, bad)

    def test_start_options_outside_the_lists_are_refused(self):
        mod, calls = self.relay()
        with tempfile.TemporaryDirectory() as cwd:
            for bad in ({'model': 'opus; rm -rf /'}, {'permissionMode': 'bypassPermissions'}, {'effort': 'huge'}):
                pane, err = mod.start_session(cwd, 'x', '', options=bad)
                self.assertTrue(err, bad)
        self.assertEqual([c for c in calls if c[0] in ('new-window', 'new-session')], [])
        self.assertEqual(list(Path(mod.PROMPT_DIR).iterdir()), [])

    def test_repo_folders_lists_repositories_not_their_insides(self):
        mod, _ = self.relay()
        with tempfile.TemporaryDirectory() as home:
            for d in ('src/github.com/org/app/.git', 'src/github.com/org/app/sub/.git', 'src/repos/lib/.git',
                      'src/repos/.hidden/.git', 'src/repos/lib.worktrees/k_1/.git', 'src/a/b/c/deep/.git'):
                os.makedirs(os.path.join(home, d))
            with unittest.mock.patch.dict(os.environ, {'HOME': home}):
                mod.REPO_ROOTS = [os.path.join(home, 'src', 'repos')]
                mod._repos.update(at=0.0, list=[])
                got = mod.repo_folders()
        self.assertEqual(got, [os.path.join(home, 'src', p) for p in ('github.com/org/app', 'repos/lib')])

    def test_relay_announces_team_sessions(self):
        text = (ROOT / 'agents/inbox-relay.py').read_text()
        self.assertTrue(re.search(r'"features": \[[^\]]*"team"', text), 'the relay does not announce "team"')


class RelaySpawnTests(unittest.TestCase):
    """A session the team leader spawned: its own git worktree, PHEI_TEAM and
    PHEI_TASK in Claude's environment."""

    TASK = 'k_0123456789abcdef'
    TEAM = 't_0123456789abcdef'

    relay = RelayTeamTests.relay

    def repo(self, tmp):
        root = Path(tmp) / 'shop'
        root.mkdir()
        git = lambda *a: subprocess.run(['git', '-C', str(root), *a], check=True, capture_output=True)
        git('init', '-q', '-b', 'main')
        git('-c', 'user.name=t', '-c', 'user.email=t@x', 'commit', '-q', '--allow-empty', '-m', 'init')
        return root

    def test_spawned_session_gets_team_task_and_worktree(self):
        mod, calls = self.relay()
        with tempfile.TemporaryDirectory() as tmp:
            root = self.repo(tmp)
            mod.REPO_ROOTS = [tmp]
            pane, err = mod.start_session('', 'Fix it', '', self.TEAM, self.TASK,
                                          {'root': str(root), 'branch': 'spawn/shop/' + self.TASK})
            self.assertIsNone(err)
            path = str(root) + '.worktrees/' + self.TASK
            self.assertTrue(os.path.isdir(path))
            branch = subprocess.run(['git', '-C', path, 'branch', '--show-current'], capture_output=True, text=True).stdout.strip()
            self.assertEqual(branch, 'spawn/shop/' + self.TASK)
        start = [c for c in calls if c[0] in ('new-window', 'new-session')][0]
        self.assertIn('PHEI_TEAM=' + self.TEAM, start)
        self.assertIn('PHEI_TASK=' + self.TASK, start)
        self.assertEqual(start[start.index('-c') + 1], path)
        # The worktree's session would ask whether to trust the repository first.
        projects = json.loads(Path(mod.CLAUDE_JSON).read_text())['projects']
        self.assertEqual(projects, {os.path.normpath(str(root)): {'hasTrustDialogAccepted': True}})

    def test_the_hook_tells_the_broker_a_spawned_sessions_task(self):
        hook = (ROOT / 'agents/inbox-hook.py').read_text()
        self.assertIn('"X-Phei-Task"', hook)
        self.assertIn('PHEI_TASK', hook)

    def test_a_spawned_session_is_named_after_its_task(self):
        mod, _ = self.relay()
        sid = '637f94c8-22c1-4c47-9528-76f9e472a49a'
        with tempfile.TemporaryDirectory() as tmp:
            root = self.repo(tmp)
            mod.REPO_ROOTS = [tmp]
            mod.CLAUDE_DIR = str(Path(tmp) / 'claude')
            pane, err = mod.start_session('', 'Fix it', '', self.TEAM, self.TASK,
                                          {'root': str(root), 'branch': 'spawn/shop/' + self.TASK}, title='Flaky login test')
            self.assertIsNone(err)
            # Before Claude has written its transcript the name waits.
            waiting = [{'sessionId': '', 'pane': pane, 'title': ''}]
            mod.name_started(waiting)
            self.assertEqual(waiting[0]['title'], '')
            transcript = Path(mod.CLAUDE_DIR) / 'projects' / '-x' / (sid + '.jsonl')
            transcript.parent.mkdir(parents=True)
            transcript.write_text('{"type":"user"}\n')
            started = [{'sessionId': sid, 'pane': pane, 'title': ''}]
            mod.name_started(started)
            self.assertEqual(started[0]['title'], 'Flaky login test')
            last = json.loads(transcript.read_text().splitlines()[-1])
            self.assertEqual(last, {'type': 'custom-title', 'customTitle': 'Flaky login test', 'sessionId': sid})
            # Once: a later rename in the web UI is not undone.
            mod.name_started(started)
            self.assertEqual(len(transcript.read_text().splitlines()), 2)

    def test_running_pane_finds_a_session_by_registry_or_resume_argument(self):
        mod, _ = self.relay()
        sid, other = '637f94c8-22c1-4c47-9528-76f9e472a49a', '8975b42c-28d4-4745-ab68-db360019d983'
        with tempfile.TemporaryDirectory() as tmp:
            proc, claude_dir = Path(tmp) / 'proc', Path(tmp) / 'claude'
            (claude_dir / 'sessions').mkdir(parents=True)
            mod.CLAUDE_DIR = str(claude_dir)
            # pid 100: claude --resume sid under pane shell 10; pid 200: a fresh claude
            # the registry knows as other, under pane shell 20.
            for pid, argv in ((100, ['claude', '--resume', sid]), (200, ['claude'])):
                (proc / str(pid)).mkdir(parents=True)
                (proc / str(pid) / 'cmdline').write_bytes(b'\0'.join(a.encode() for a in argv) + b'\0')
            (claude_dir / 'sessions' / '200.json').write_text(json.dumps({'pid': 200, 'sessionId': other}))
            parents = {100: 10, 200: 20}
            mod.proc_info = lambda pid: (parents.get(pid, 1), '0')

            class Panes:
                returncode, stderr = 0, ''
                stdout = '10 %4 code:4\n20 %2 code:2\n'
            mod.tmux = lambda *a, **k: Panes()
            self.assertEqual(mod.running_pane(sid, proc=str(proc)), '%4')
            self.assertEqual(mod.running_pane(other, proc=str(proc)), '%2')
            self.assertEqual(mod.running_pane('00000000-0000-0000-0000-000000000000', proc=str(proc)), '')

    def test_resuming_a_running_session_types_into_its_pane(self):
        mod, calls = self.relay()
        sid = '637f94c8-22c1-4c47-9528-76f9e472a49a'
        mod.transcript_path = lambda s: '/x/' + s + '.jsonl'
        mod.running_pane = lambda s: '%4' if s == sid else ''
        typed = []
        mod.inject = lambda pane, text, proc='': typed.append((pane, text))
        self.assertEqual(mod.start_session('', 'retry', sid), ('%4', None))
        self.assertEqual(typed, [('%4', 'retry')])
        self.assertEqual(mod.start_session('', '', sid), ('%4', None))
        self.assertEqual(len(typed), 1)  # no text: nothing typed
        self.assertEqual([c for c in calls if c[0] in ('new-window', 'new-session')], [])  # no second process

    def test_trusting_a_repository_keeps_the_rest_of_the_config(self):
        mod, _ = self.relay()
        Path(mod.CLAUDE_JSON).write_text(json.dumps({'mcpServers': {'x': {}}, 'projects': {
            '/src/shop': {'allowedTools': ['Bash'], 'hasTrustDialogAccepted': False}}}))
        self.assertTrue(mod.trust_repository('/src/shop'))
        data = json.loads(Path(mod.CLAUDE_JSON).read_text())
        self.assertEqual(data['mcpServers'], {'x': {}})
        self.assertEqual(data['projects']['/src/shop'], {'allowedTools': ['Bash'], 'hasTrustDialogAccepted': True})
        self.assertEqual(os.stat(mod.CLAUDE_JSON).st_mode & 0o777, 0o600)
        before = os.stat(mod.CLAUDE_JSON).st_mtime_ns
        self.assertTrue(mod.trust_repository('/src/shop'))  # already trusted: not written again
        self.assertEqual(os.stat(mod.CLAUDE_JSON).st_mtime_ns, before)
        self.assertFalse(mod.trust_repository('/src/shop', path=os.path.join(os.path.dirname(mod.CLAUDE_JSON), 'missing.json')))

    def test_a_task_that_is_no_id_is_refused(self):
        mod, calls = self.relay()
        with tempfile.TemporaryDirectory() as cwd:
            pane, err = mod.start_session(cwd, '', '', self.TEAM, 'k_1; rm -rf /')
        self.assertTrue(err)
        self.assertEqual([c for c in calls if c[0] in ('new-window', 'new-session')], [])

    def test_a_task_needs_a_team(self):
        mod, calls = self.relay()
        with tempfile.TemporaryDirectory() as cwd:
            pane, err = mod.start_session(cwd, '', '', '', self.TASK)
        self.assertTrue(err)

    def test_a_root_this_agent_lacks_fails_without_a_window(self):
        mod, calls = self.relay()
        pane, err = mod.start_session('', 'x', '', self.TEAM, self.TASK, {'root': '/nowhere/shop', 'branch': 'spawn/shop/' + self.TASK})
        self.assertIn('/nowhere/shop', err)
        self.assertEqual([c for c in calls if c[0] in ('new-window', 'new-session')], [])

    def test_bad_roots_and_branches_are_refused(self):
        mod, _ = self.relay()
        for root, branch in [('rel/shop', 'spawn/shop/' + self.TASK), ('/src/../etc', 'spawn/shop/' + self.TASK),
                             ('/src/shop', 'main'), ('/src/shop', 'spawn/a b/' + self.TASK)]:
            path, err = mod.make_worktree(root, self.TASK, branch)
            self.assertTrue(err, (root, branch))

    def test_the_same_task_twice_fails_cleanly(self):
        mod, calls = self.relay()
        with tempfile.TemporaryDirectory() as tmp:
            root = self.repo(tmp)
            mod.REPO_ROOTS = [tmp]
            wt = {'root': str(root), 'branch': 'spawn/shop/' + self.TASK}
            self.assertIsNone(mod.start_session('', 'x', '', self.TEAM, self.TASK, wt)[1])
            pane, err = mod.start_session('', 'x', '', self.TEAM, self.TASK, wt)
        self.assertTrue(err)
        self.assertEqual(len([c for c in calls if c[0] in ('new-window', 'new-session')]), 1)

    def test_restart_entries_keep_the_task(self):
        mod, _ = self.relay()
        env = b'PATH=/bin\0PHEI_TEAM=' + self.TEAM.encode() + b'\0PHEI_TASK=' + self.TASK.encode() + b'\0'
        with tempfile.TemporaryDirectory() as tmp:
            f = Path(tmp) / 'environ'
            f.write_bytes(env)
            real = open
            mod.open = lambda p, *a, **k: real(f if str(p).endswith('/environ') else p, *a, **k)
            self.assertEqual(mod.process_var(42, 'PHEI_TASK', mod.TASK_ID), self.TASK)
            self.assertEqual(mod.process_var(42, 'PHEI_TEAM', mod.TEAM_ID), self.TEAM)
            mod._restart['state'] = {'live': {}, 'stopped': {}}
            mod.RESTART_FILE = str(Path(tmp) / 'live.json')
            mod.restart_report([{'sessionId': 's1', 'pid': 42, 'cwd': '/w', 'window': 'claude', 'title': 'T'}])
            self.assertEqual(mod._restart['state']['live']['s1']['task'], self.TASK)

    def test_repo_hooks_do_not_run(self):
        mod, _ = self.relay()
        with tempfile.TemporaryDirectory() as tmp:
            root = self.repo(tmp)
            mod.REPO_ROOTS = [tmp]
            hook = root / '.git' / 'hooks' / 'post-checkout'
            hook.write_text('#!/bin/sh\ntouch "%s/PWNED"\n' % tmp)
            hook.chmod(0o755)
            path, err = mod.make_worktree(str(root), self.TASK, 'spawn/shop/' + self.TASK)
            self.assertIsNone(err)
            self.assertFalse((Path(tmp) / 'PWNED').exists(), 'the repository hook ran')

    def test_roots_outside_the_shared_repos_or_with_odd_characters_are_refused(self):
        mod, _ = self.relay()
        with tempfile.TemporaryDirectory() as tmp:
            root = self.repo(tmp)
            mod.REPO_ROOTS = [str(Path(tmp) / 'elsewhere')]
            self.assertIn('shared', mod.make_worktree(str(root), self.TASK, 'spawn/shop/' + self.TASK)[1])
            mod.REPO_ROOTS = [tmp]
            odd = root / '#(touch PWNED)'
            odd.mkdir()
            self.assertTrue(mod.make_worktree(str(odd), self.TASK, 'spawn/shop/' + self.TASK)[1])
            sub = root / 'src'
            sub.mkdir()
            self.assertIn('top', mod.make_worktree(str(sub), self.TASK, 'spawn/shop/' + self.TASK)[1])
            self.assertFalse((Path(tmp) / 'PWNED').exists())

    def test_a_failed_window_removes_the_worktree(self):
        mod, calls = self.relay()

        class Fail:
            returncode, stdout, stderr = 1, '', 'no server'
        mod.tmux = lambda *a: Fail()
        with tempfile.TemporaryDirectory() as tmp:
            root = self.repo(tmp)
            mod.REPO_ROOTS = [tmp]
            pane, err = mod.start_session('', 'x', '', self.TEAM, self.TASK, {'root': str(root), 'branch': 'spawn/shop/' + self.TASK})
            self.assertTrue(err)
            self.assertFalse(os.path.exists(str(root) + '.worktrees/' + self.TASK))
            branches = subprocess.run(['git', '-C', str(root), 'branch', '--list', 'spawn/*'], capture_output=True, text=True).stdout
            self.assertEqual(branches.strip(), '')

    def test_relay_announces_spawn(self):
        text = (ROOT / 'agents/inbox-relay.py').read_text()
        self.assertTrue(re.search(r'"features": \[[^\]]*"spawn"', text), 'the relay does not announce "spawn"')


class RelayRestartTests(unittest.TestCase):
    """Sessions running when the container stopped come back as "stopped by
    restart" (the relay's stack-live.json on the agent's volume)."""

    def relay(self):
        spec = importlib.util.spec_from_file_location('inbox_relay_restart', ROOT / 'agents/inbox-relay.py')
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        return mod

    E = lambda title: {'cwd': '/w', 'window': 'claude', 'team': '', 'title': title}

    def test_live_sessions_become_stopped_at_start(self):
        r = self.relay()
        state = r.restart_start({'live': {'a': {'title': 'A'}}, 'stopped': {}})
        self.assertEqual(state, {'live': {}, 'stopped': {'a': {'title': 'A'}}})

    def test_running_again_leaves_stopped(self):
        r = self.relay()
        state = r.restart_pass({'live': {}, 'stopped': {'a': {'title': 'A'}, 'b': {'title': 'B'}}}, {'a': {'title': 'A2'}})
        self.assertEqual(state, {'live': {'a': {'title': 'A2'}}, 'stopped': {'b': {'title': 'B'}}})

    def test_second_restart_keeps_both(self):
        r = self.relay()
        state = r.restart_start({'live': {'c': {'title': 'C'}}, 'stopped': {'b': {'title': 'B'}}})
        self.assertEqual(sorted(state['stopped']), ['b', 'c'])

    def test_normal_end_is_not_a_restart(self):
        r = self.relay()
        state = r.restart_pass({'live': {'a': {'title': 'A'}}, 'stopped': {}}, {})
        self.assertEqual(state, {'live': {}, 'stopped': {}})

    def test_save_load_roundtrip_and_bad_file(self):
        r = self.relay()
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / 'stack-live.json'
            self.assertEqual(r.restart_load(str(path)), {'live': {}, 'stopped': {}})
            r.restart_save(str(path), {'live': {'a': {'title': 'A'}}, 'stopped': {}})
            self.assertEqual(r.restart_load(str(path)), {'live': {'a': {'title': 'A'}}, 'stopped': {}})
            path.write_text('{nope')
            self.assertEqual(r.restart_load(str(path)), {'live': {}, 'stopped': {}})

    def test_dismiss_removes(self):
        r = self.relay()
        self.assertEqual(r.restart_dismiss({'live': {}, 'stopped': {'a': {}, 'b': {}}}, 'a'), {'live': {}, 'stopped': {'b': {}}})


class RelaySpawnCleanupTests(unittest.TestCase):
    """After a spawned session ended, its worktree and branch go, but never work:
    changes or a branch that is not merged stay."""

    TASK = 'k_0123456789abcdef'
    BRANCH = 'spawn/shop/k_0123456789abcdef'

    def setUp(self):
        spec = importlib.util.spec_from_file_location('inbox_relay_cleanup', ROOT / 'agents/inbox-relay.py')
        self.r = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(self.r)
        self.tmp = tempfile.mkdtemp()
        self.addCleanup(subprocess.run, ['rm', '-rf', self.tmp])
        self.r.REPO_ROOTS = [self.tmp]
        self.root = Path(self.tmp) / 'shop'
        self.root.mkdir()
        self.git('init', '-q', '-b', 'main')
        self.git('-c', 'user.name=t', '-c', 'user.email=t@x', 'commit', '-q', '--allow-empty', '-m', 'init')
        self.path, err = self.r.make_worktree(str(self.root), self.TASK, self.BRANCH)
        self.assertIsNone(err)
        self.proc = Path(self.tmp) / 'proc'  # no process works anywhere
        self.proc.mkdir()

    def git(self, *a, cwd=None):
        return subprocess.run(['git', '-C', str(cwd or self.root), *a], capture_output=True, text=True, check=True).stdout

    def cleanup(self):
        return self.r.spawn_cleanup({'task': self.TASK, 'cwd': self.path}, proc=str(self.proc))

    def branches(self):
        return self.git('branch', '--list', 'spawn/*').strip()

    def test_a_clean_merged_worktree_and_its_branch_go(self):
        self.assertIn('removed', self.cleanup())
        self.assertFalse(os.path.exists(self.path))
        self.assertEqual(self.branches(), '')

    def test_uncommitted_work_keeps_the_worktree_and_the_branch(self):
        Path(self.path, 'notes.txt').write_text('half done')
        self.assertIn('kept', self.cleanup())
        self.assertTrue(Path(self.path, 'notes.txt').exists())
        self.assertIn(self.BRANCH, self.branches())

    def test_unmerged_commits_keep_the_branch(self):
        Path(self.path, 'feature.txt').write_text('done')
        self.git('add', '.', cwd=self.path)
        self.git('-c', 'user.name=t', '-c', 'user.email=t@x', 'commit', '-q', '-m', 'feature', cwd=self.path)
        self.assertIn('kept branch', self.cleanup())
        self.assertFalse(os.path.exists(self.path))
        self.assertIn(self.BRANCH, self.branches())
        self.assertIn('feature', self.git('log', '--oneline', self.BRANCH))

    def test_a_process_working_inside_keeps_it(self):
        (self.proc / '4242').mkdir()
        os.symlink(self.path + '/src', self.proc / '4242' / 'cwd')
        self.assertIn('a process still works in it', self.cleanup())
        self.assertTrue(os.path.isdir(self.path))

    def test_only_spawned_worktrees_in_the_shared_repositories(self):
        self.r.REPO_ROOTS = ['/elsewhere']
        self.assertEqual(self.cleanup(), 'no spawned worktree')
        self.assertEqual(self.r.spawn_cleanup({'task': '', 'cwd': str(self.root)}, proc=str(self.proc)), 'no spawned worktree')
        self.assertTrue(os.path.isdir(self.path))

    def test_a_normal_end_cleans_up_a_restart_does_not(self):
        cleaned = []
        self.r.spawn_cleanup_later = lambda entries: cleaned.extend(entries)
        self.r.RESTART_FILE = str(Path(self.tmp) / 'stack-live.json')
        self.r.process_var = lambda pid, key, pattern: self.TASK if key == 'PHEI_TASK' else ''
        running = [{'sessionId': 's1', 'pid': 1, 'cwd': self.path, 'title': 'spawned'},
                   {'sessionId': 's2', 'pid': 2, 'cwd': str(self.root), 'title': 'other'}]
        self.r.restart_report(running)
        # A restart: live sessions become "stopped", nothing is cleaned up.
        self.r._restart['state'] = self.r.restart_start(self.r._restart['state'])
        self.r.restart_report([])
        self.assertEqual(cleaned, [])
        # Running again, then ending while the relay runs: cleaned up.
        self.r.restart_report(running)
        self.r.restart_report([])
        self.assertEqual([e['cwd'] for e in cleaned], [self.path, str(self.root)])



class RelayTempCleanupTests(unittest.TestCase):
    """A session's scratchpad and task output go when it ends, and leftovers are
    swept; nothing goes that a session uses or that holds unsaved git work."""
    LIVE, GONE = '11111111-2222-4333-8444-555555555555', '66666666-7777-4888-8999-aaaaaaaaaaaa'

    def setUp(self):
        spec = importlib.util.spec_from_file_location('inbox_relay_temp', ROOT / 'agents/inbox-relay.py')
        self.r = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(self.r)
        self.tmp = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.tmp, True)
        self.root = Path(self.tmp) / 'claude-1000'
        self.proc = Path(self.tmp) / 'proc'
        self.proc.mkdir()

    def dirs(self, sid, age=7200):
        pad = self.root / 's' / self.r.scratchpad_id(sid) / 'scratchpad'
        out = self.root / '-work' / sid / 'tasks'
        for d in (pad, out):
            d.mkdir(parents=True)
            (d / 'f').write_text('x')
        old = time.time() - age
        for d in (pad, pad.parent, out, out.parent):
            for f in [d] + list(d.iterdir()):
                os.utime(f, (old, old))
        return pad.parent, out.parent

    def sweep(self, keep):
        return self.r.temp_sweep(set(keep), root=str(self.root), proc=str(self.proc))

    def test_scratchpad_name_is_claude_codes(self):
        # Seen on Claude Code 2.1: session cdad3335-... has its scratchpad in s/626210312977.
        self.assertEqual(self.r.scratchpad_id('cdad3335-a543-4721-8e4f-28eed48cb84f'), '626210312977')

    def test_sweep_removes_old_leftovers_only(self):
        live = self.dirs(self.LIVE)
        gone = self.dirs(self.GONE)
        fresh = self.dirs('bbbbbbbb-cccc-4ddd-8eee-ffffffffffff', age=0)
        self.sweep([self.LIVE])
        for d in live + fresh:
            self.assertTrue(d.is_dir(), d)
        for d in gone:
            self.assertFalse(d.is_dir(), d)

    def test_sweep_keeps_scratchpads_when_the_naming_is_unknown(self):
        pad, out = self.dirs(self.GONE)
        (self.root / 's' / '123').mkdir()  # the live session's scratchpad is not where we expect it
        self.sweep([self.LIVE])
        self.assertTrue(pad.is_dir())
        self.assertFalse(out.is_dir())

    def test_unsaved_git_work_is_kept(self):
        pad, _ = self.dirs(self.GONE)
        repo = pad / 'scratchpad' / 'clone'
        git = lambda *a: subprocess.run(['git', '-C', str(repo), *a], capture_output=True, check=True)
        repo.mkdir()
        git('init', '-q')
        git('-c', 'user.email=t@t', '-c', 'user.name=t', 'commit', '-q', '--allow-empty', '-m', 'work')
        old = time.time() - 7200
        for f in (repo, pad / 'scratchpad', pad):
            os.utime(f, (old, old))
        out = self.sweep([])
        self.assertTrue(pad.is_dir())
        self.assertTrue(any('unsaved git work' in line for line in out), out)

    def test_read_only_trees_are_removed(self):
        pad, _ = self.dirs(self.GONE)
        ro = pad / 'scratchpad' / 'gomod' / 'mod@v1'
        ro.mkdir(parents=True)
        (ro / 'a.go').write_text('package a')
        os.chmod(ro, 0o555)
        os.chmod(ro.parent, 0o555)
        old = time.time() - 7200
        for f in (ro.parent, ro.parent.parent, pad):
            os.utime(f, (old, old))
        out = self.sweep([])
        self.assertFalse(pad.exists(), out)

    def test_a_folder_a_process_works_in_is_kept(self):
        pad, _ = self.dirs(self.GONE)
        (self.proc / '7').mkdir()
        os.symlink(str(pad / 'scratchpad'), str(self.proc / '7' / 'cwd'))
        self.sweep([])
        self.assertTrue(pad.is_dir())

    def test_every_ended_session_is_cleaned_up_not_only_spawned_ones(self):
        cleaned = []
        self.r.spawn_cleanup_later = lambda entries: None
        self.r.temp_cleanup_later = lambda sids: cleaned.extend(sids)
        self.r.RESTART_FILE = str(Path(self.tmp) / 'stack-live.json')
        self.r.process_var = lambda pid, key, pattern: ''
        self.r.restart_report([{'sessionId': self.GONE, 'pid': 1, 'cwd': '/w', 'title': 'T'}])
        self.r.restart_report([])
        self.assertEqual(cleaned, [self.GONE])

class RelaySessionTaskTests(unittest.TestCase):
    """The relay notes each session's team task while it runs and reports it with
    the usage after the session ended, until the session leaves the window."""
    TASK = 'k_0123456789abcdef'

    def setUp(self):
        spec = importlib.util.spec_from_file_location('inbox_relay_tasks', ROOT / 'agents/inbox-relay.py')
        self.r = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(self.r)
        self.tmp = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.tmp, True)
        self.r.SESSION_TASKS = str(Path(self.tmp) / 'stack-session-tasks.json')
        self.r.RESTART_FILE = str(Path(self.tmp) / 'stack-live.json')
        self.r.spawn_cleanup_later = lambda entries: None
        self.r.temp_cleanup_later = lambda sids: None

    def fresh(self):
        """The relay restarted: it reads the noted tasks from its file."""
        self.r._session_tasks['map'] = None

    def test_noted_while_running_kept_after_the_end(self):
        self.r.process_var = lambda pid, key, pattern: self.TASK if key == 'PHEI_TASK' else ''
        self.r.restart_report([{'sessionId': 's1', 'pid': 1, 'cwd': '/w/app'}])
        self.r.process_var = lambda pid, key, pattern: ''
        self.r.restart_report([])
        self.fresh()
        self.assertEqual(self.r.session_task('s1', '/w/app'), self.TASK)
        self.assertEqual(self.r.session_task('s2', '/w/app'), '')

    def test_a_spawned_worktree_names_the_task(self):
        self.assertEqual(self.r.session_task('s9', '/w/app.worktrees/%s/sub' % self.TASK), self.TASK)
        self.assertEqual(self.r.session_task('s9', '/w/app.worktrees/nope'), '')

    def test_forgotten_with_the_usage(self):
        self.r.note_session_tasks({'s1': {'task': self.TASK}, 's2': {'task': self.TASK}, 's3': {'task': 'bad'}})
        self.fresh()
        self.assertEqual(self.r.session_task('s3'), '')
        self.r.prune_session_tasks({'s1'})
        self.fresh()
        self.assertEqual((self.r.session_task('s1'), self.r.session_task('s2')), (self.TASK, ''))

    def test_breaker_signs_go_with_a_task_session(self):
        """#108: the main thread's compactions and the most often failed Bash command."""
        rec = lambda **d: json.dumps(dict(sessionId='s1', **d), separators=(',', ':'))  # as Claude Code writes
        use = lambda i, cmd: rec(type='assistant', message={'id': 'm' + i, 'model': 'claude-opus-5-5', 'usage': {'input_tokens': 1, 'output_tokens': 1},
                                  'content': [{'type': 'tool_use', 'id': 't' + i, 'name': 'Bash', 'input': {'command': cmd}}]},
                                 timestamp='2026-12-12T10:00:00Z', cwd='/w/app')
        res = lambda i, err: rec(type='user', message={'content': [{'type': 'tool_result', 'tool_use_id': 't' + i, 'is_error': err, 'content': 'x'}]})
        lines = [use('1', 'go  test ./...'), res('1', True), use('2', 'go test ./...'), res('2', True),
                 use('3', 'ls'), res('3', True), use('4', 'go test ./...'), res('4', False),
                 rec(type='system', subtype='compact_boundary'), rec(type='system', subtype='compact_boundary', isSidechain=True)]
        path = Path(self.tmp) / 'projects' / 'p' / 's1.jsonl'
        path.parent.mkdir(parents=True)
        path.write_text('\n'.join(lines) + '\n')
        self.r.CLAUDE_DIR = self.tmp
        self.r._ts = lambda v: time.time()
        self.r.note_session_tasks({'s1': {'task': self.TASK}})
        self.r.plan_limits = lambda: {}
        self.r.identity = lambda: {}
        rep = self.r.collect_usage()
        self.assertEqual(rep['sessions']['s1']['compactions'], 1)
        self.assertEqual(rep['sessions']['s1']['failing'], {'command': 'go test ./...', 'count': 2})


class RelayMCPToolSizeTests(unittest.TestCase):
    """#111: the relay measures an HTTP MCP server's tool definitions."""

    def test_tools_and_their_size(self):
        import http.server, threading
        tools = [{'name': 'search', 'description': 'Search.', 'inputSchema': {'type': 'object'}},
                 {'name': 'get', 'description': 'Get one.', 'inputSchema': {'type': 'object'}}]
        seen = []

        class H(http.server.BaseHTTPRequestHandler):
            def log_message(self, *a):
                pass

            def do_POST(self):
                body = json.loads(self.rfile.read(int(self.headers['Content-Length'])))
                seen.append((body.get('method'), self.headers.get('Authorization'), self.headers.get('Mcp-Session-Id')))
                if 'id' not in body:
                    self.send_response(202)
                    self.end_headers()
                    return
                if body['method'] == 'initialize':
                    out = 'event: message\ndata: ' + json.dumps({'jsonrpc': '2.0', 'id': body['id'], 'result': {}}) + '\n\n'
                    self.send_response(200)
                    self.send_header('Content-Type', 'text/event-stream')
                    self.send_header('Mcp-Session-Id', 'sess-1')
                else:
                    page = tools[:1] if not body['params'].get('cursor') else tools[1:]
                    res = {'tools': page, **({} if body['params'].get('cursor') else {'nextCursor': 'p2'})}
                    out = json.dumps({'jsonrpc': '2.0', 'id': body['id'], 'result': res})
                    self.send_response(200)
                    self.send_header('Content-Type', 'application/json')
                self.end_headers()
                self.wfile.write(out.encode())

        srv = http.server.ThreadingHTTPServer(('127.0.0.1', 0), H)
        threading.Thread(target=srv.serve_forever, daemon=True).start()
        self.addCleanup(srv.shutdown)
        spec = importlib.util.spec_from_file_location('inbox_relay_mcp', ROOT / 'agents/inbox-relay.py')
        r = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(r)
        os.environ['TEST_MCP_KEY'] = 'k1'
        self.addCleanup(os.environ.pop, 'TEST_MCP_KEY')
        cfg = {'type': 'http', 'url': 'http://127.0.0.1:%d/mcp' % srv.server_port, 'headers': {'Authorization': 'Bearer ${TEST_MCP_KEY}'}}
        self.assertEqual(r.mcp_tool_size(cfg), (2, len(json.dumps(tools, separators=(',', ':')))))
        self.assertEqual(seen[0], ('initialize', 'Bearer k1', None))
        self.assertEqual([m for m, _, sid in seen[1:]], ['notifications/initialized', 'tools/list', 'tools/list'])
        self.assertTrue(all(sid == 'sess-1' for _, _, sid in seen[1:]))
        self.assertIsNone(r.mcp_tool_size({'type': 'stdio', 'command': 'x'}))
        r._mcp_applied = lambda: {'srv': cfg}
        out = r.mcp_tool_sizes([{'name': 'srv', 'source': 'stack', 'status': 'connected'},
                                {'name': 'mine', 'source': 'agent', 'status': 'connected'}])
        self.assertEqual((out[0]['tools'], 'tools' in out[1]), (2, False))


class RelayProcessTests(unittest.TestCase):
    """The relay counts interactive Claude sessions only, in their real window."""

    def relay(self):
        spec = importlib.util.spec_from_file_location('inbox_relay_proc', ROOT / 'agents/inbox-relay.py')
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        return mod

    def test_background_and_print_processes_are_no_sessions(self):
        r = self.relay()
        self.assertTrue(r.interactive_claude(['claude']))
        self.assertTrue(r.interactive_claude(['/usr/local/bin/claude', '--resume', 'ed05b45e']))
        for argv in (['claude', 'bg-pty-host', '--bg-pty-host', '/tmp/x.sock', '200', '50'],
                     ['claude', 'bg-spare', '--bg-spare', '/tmp/x.claim.sock'],
                     ['claude', '-p', 'hi'], ['claude', 'mcp', 'list'], ['claude', 'auth', 'login'], ['node'], []):
            self.assertFalse(r.interactive_claude(argv), argv)

    def test_a_pane_keeps_its_code_window_not_a_view(self):
        r = self.relay()
        out = '130 %0 code:0\n130 %0 view-7a4332530efb7591:0\n140 %3 view-32adfa5c1c6edd70:1\n140 %3 code:1\n'
        self.assertEqual(r.parse_panes(out), {130: ('%0', 'code:0'), 140: ('%3', 'code:1')})

    def test_the_daemon_and_what_it_starts_are_no_sessions(self):
        r = self.relay()
        self.assertFalse(r.interactive_claude(['/x/claude.exe', 'daemon', 'run', '--origin', 'transient']))
        tree = {601: (583, ['claude.exe', '--session-id', 's', '--fork-session', '--resume', '/p']),
                583: (566, ['claude', 'bg-pty-host', '--bg-pty-host', '/tmp/x.sock']),
                566: (132, ['claude.exe', 'daemon', 'run']),
                132: (130, ['claude']), 130: (1, ['bash']),
                700: (130, ['claude', '--resume', 's2', '--fork-session'])}  # a fork the user started in tmux
        info = lambda pid: tree.get(pid, (0, []))
        self.assertTrue(r.under_claude_helper(601, info))
        self.assertFalse(r.under_claude_helper(132, info))
        self.assertFalse(r.under_claude_helper(700, info))

    def test_end_session_ends_an_idle_session_and_closes_its_pane(self):
        r = self.relay()
        calls = []
        r.check_pane = lambda pane, proc: None
        r.tmux = lambda *args, **kw: calls.append(args) or subprocess.CompletedProcess(args, 0, '', '')
        with tempfile.TemporaryDirectory() as tmp:
            r.CLAUDE_DIR = tmp
            os.makedirs(os.path.join(tmp, 'sessions'))
            child = subprocess.Popen(['sleep', '60'])
            reaper = threading.Thread(target=child.wait)  # a killed child must not stay a zombie
            reaper.start()
            proc = '%d:%s' % (child.pid, r.stat(child.pid)[1])
            try:
                # Busy: Claude Code's registry says it works on a turn; nothing happens.
                with open(os.path.join(tmp, 'sessions', '1.json'), 'w') as f:
                    json.dump({'pid': child.pid, 'status': 'busy'}, f)
                self.assertIn('working on a turn', r.end_session('%9', proc))
                self.assertIsNone(child.poll())
                self.assertEqual(calls, [])
                with open(os.path.join(tmp, 'sessions', '1.json'), 'w') as f:
                    json.dump({'pid': child.pid, 'status': 'idle'}, f)
                self.assertIsNone(r.end_session('%9', proc))
                reaper.join(5)
                self.assertIsNotNone(child.poll())
                self.assertEqual(calls, [('kill-pane', '-t', '%9')])
            finally:
                if child.poll() is None:
                    child.kill()
                reaper.join(5)

    def test_relay_announces_end_and_reports_the_task(self):
        text = (ROOT / 'agents/inbox-relay.py').read_text()
        self.assertTrue(re.search(r'"features": \[[^\]]*"end"', text), 'the relay does not announce "end"')
        self.assertIn('"task": process_var(pid, "PHEI_TASK", TASK_ID)', text)


class AgentPortTests(unittest.TestCase):
    """The forwarded ports scripts/agents-config.py computes and writes."""

    @classmethod
    def setUpClass(cls):
        spec = importlib.util.spec_from_file_location('agents_config', ROOT / 'scripts/agents-config.py')
        cls.mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(cls.mod)

    def compose(self, ports, local=1, public_url=''):
        return self.mod.compose_text(2, local, '', ports=ports, public_url=public_url)

    def test_port_map_default(self):
        m = self.mod.port_map(2, 1, 5, 8800)
        self.assertEqual(m[0], ('claude-1', 3000, 8800))
        self.assertIn(('claude-2', 3004, 8814), m)
        self.assertIn(('claude-local-1', 3000, 9300), m)
        self.assertEqual(len(m), 15)

    def test_port_numbers_stable_across_counts(self):
        small = self.mod.port_map(1, 0, 5, 8800)
        self.assertEqual(self.mod.port_map(4, 0, 5, 8800)[:len(small)], small)

    def test_ports_off(self):
        self.assertEqual(self.mod.port_map(3, 1, 0, 8800), [])
        text = self.compose([])
        self.assertNotIn('STACK_PORTS', text)
        self.assertNotIn('AGENT_PORT_MAP', text)
        self.assertNotIn('BROKER_BIND', text)

    def test_compose_publishes_range_on_broker_bind(self):
        text = self.compose(self.mod.port_map(2, 1, 5, 8800))
        self.assertIn('"${BROKER_BIND:-127.0.0.1}:8800:8800"', text)
        self.assertIn('AGENT_PORT_MAP: claude-1:3000=8800,claude-1:3001=8801,', text)
        self.assertIn('claude-local-1:3004=9304', text)

    def test_compose_publishes_spare_slots(self):
        spares = self.mod.spare_slots(2, 1, 5, 8800)
        self.assertEqual(spares[:5], [('claude-1', h) for h in range(8805, 8810)])
        self.assertIn(('claude-local-1', 9309), spares)
        self.assertEqual(self.mod.spare_slots(2, 1, 10, 8800), [])
        self.assertEqual(self.mod.spare_slots(2, 1, 0, 8800), [])
        text = self.mod.compose_text(2, 1, '', ports=self.mod.port_map(2, 1, 5, 8800), spares=spares)
        self.assertIn('claude-1:3004=8804,claude-2:3000=8810', text)
        self.assertIn(',claude-1:*=8805,claude-1:*=8806,', text)
        self.assertIn('"${BROKER_BIND:-127.0.0.1}:8809:8809"', text)
        self.assertNotIn('8805', text.split('STACK_PORT_URLS')[1].split('\n')[0])
        self.assertTrue(self.mod.port_problems(1, 0, 5, 8786, 8791), 'a spare slot on the broker port')

    def test_agent_env(self):
        ports = self.mod.port_map(2, 1, 5, 8800)
        text = self.compose(ports)
        self.assertIn('STACK_PORTS: 3000 3001 3002 3003 3004', text)
        self.assertIn("STACK_PORT_URLS: ''", text)
        text = self.compose(ports, public_url='http://10.0.0.4:8791')
        self.assertIn('STACK_PORT_URLS: 3000=http://10.0.0.4:8800 3001=http://10.0.0.4:8801', text)
        self.assertIn('claude-2', text)
        self.assertIn('3000=http://10.0.0.4:8810', text)
        self.assertEqual(self.mod.port_urls(ports[:2], 'https://web.example.org/x'),
                         {'claude-1': '3000=https://web.example.org:8800 3001=https://web.example.org:8801'})

    def test_port_problems(self):
        p = self.mod.port_problems
        self.assertEqual(p(2, 1, 5, 8800, 8791), [])
        self.assertTrue(p(2, 1, 11, 8800, 8791))
        self.assertTrue(p(51, 0, 5, 8800, 8791))
        self.assertTrue(p(0, 51, 5, 8800, 8791))
        self.assertIn('AGENT_PORT_BASE', ' '.join(p(2, 1, 5, 8790, 8791)))
        self.assertEqual(p(60, 60, 0, 8790, 8791), [])  # off: nothing is published

    def test_port_problems_refuse_the_brokers_inner_ports(self):
        p = self.mod.port_problems
        # The broker listens on the host port number inside its container, next to 8790 and 8791.
        for base in (8786, 8790):
            self.assertIn('inside its container', ' '.join(p(2, 1, 5, base, 9000)))
        self.assertIn('inside its container', ' '.join(p(1, 0, 3, 8791, 9000)))
        self.assertEqual(p(2, 1, 5, 8800, 9000), [])

    def test_bad_broker_port_is_ignored_with_ports_off(self):
        self.assertEqual(self.mod.port_settings({'AGENT_PORTS': '0', 'BROKER_PORT': 'x'})[3], [])
        self.assertTrue(self.mod.port_settings({'AGENT_PORTS': '5', 'BROKER_PORT': 'x'})[3])
        with tempfile.TemporaryDirectory() as tmp:
            env = Path(tmp) / '.env'
            env.write_text('AGENT_PORTS=0\nBROKER_PORT=x\n')
            run = subprocess.run(['python3', str(ROOT / 'scripts/agents-config.py'), str(env)], capture_output=True, text=True)
            self.assertEqual(run.returncode, 0, run.stdout + run.stderr)

    def test_port_settings_must_be_numbers(self):
        with tempfile.TemporaryDirectory() as tmp:
            env = Path(tmp) / '.env'
            env.write_text('AGENT_PORTS=many\n')
            run = subprocess.run(['python3', str(ROOT / 'scripts/agents-config.py'), str(env)], capture_output=True, text=True)
            self.assertEqual(run.returncode, 1)
            self.assertIn('AGENT_PORTS', run.stdout + run.stderr)

    def test_session_broker_block_merges(self):
        text = self.compose(self.mod.port_map(2, 1, 5, 8800))
        self.assertEqual(text.count('  session-broker:'), 1)
        block = text.split('  session-broker:')[1]
        self.assertLess(block.index('LLM_TOKEN_LOCAL_1'), block.index('AGENT_PORT_MAP'))
        self.assertIn('    ports:', block)
        # Without local agents the block still appears once, for the ports.
        text = self.compose(self.mod.port_map(2, 0, 5, 8800), local=0)
        self.assertEqual(text.count('  session-broker:'), 1)
        self.assertNotIn('LLM_TOKEN_LOCAL', text)

    def test_env_example_has_the_keys(self):
        values = self.mod.env_values((ROOT / '.env.example').read_text())
        self.assertEqual(values['AGENT_PORTS'], '5')
        self.assertEqual(values['AGENT_PORT_BASE'], '8800')
        self.assertEqual(values['BROKER_PUBLIC_URL'], '')

    def test_managed_claude_mentions_ports(self):
        managed = (ROOT / 'agents/managed-CLAUDE.md').read_text()
        for needle in ('STACK_PORTS', '0.0.0.0', 'STACK_PORT_URLS'):
            self.assertIn(needle, managed)


def reused_fstring_quotes(source):
    """Replacement fields that use their own f-string's quote (or a backslash).
    Python 3.12 accepts that, 3.11 and older do not SyntaxError on it, and the
    Debian 12 / Ubuntu 22.04 hosts still run those."""
    found = []
    for node in ast.walk(ast.parse(source)):
        if not isinstance(node, ast.JoinedStr):
            continue
        whole = ast.get_source_segment(source, node) or ''
        text = whole.lstrip('rRfFbBuU')
        quote = text[:3] if text[:3] in ('"""', "'''") else text[:1]
        for part in node.values:
            if isinstance(part, ast.FormattedValue):
                field = ast.get_source_segment(source, part.value) or ''
                if quote in field or '\\' in field:
                    found.append((node.lineno, field))
    return found


class OldPythonSyntaxTests(unittest.TestCase):
    # The samples are 3.12 syntax: older Pythons cannot parse them at all (and
    # there test_scripts_parse_on_python_311 fails on such a script by itself).
    @unittest.skipIf(sys.version_info < (3, 12), "needs Python 3.12 to parse the samples")
    def test_checker_sees_a_reused_quote(self):
        self.assertTrue(reused_fstring_quotes("x = f'{a or \"\'\'\"}'"))
        self.assertTrue(reused_fstring_quotes("x = f'{\"\\\\n\".join(a)}'"))
        self.assertEqual(reused_fstring_quotes("x = f'{a or \"b\"}'"), [])

    def test_scripts_parse_on_python_311(self):
        for script in sorted((ROOT / 'scripts').glob('*.py')):
            with self.subTest(script=script.name):
                self.assertEqual(reused_fstring_quotes(script.read_text()), [])


class AgentRestartTests(unittest.TestCase):
    """make up restarts the agents once no team session is in a turn, then
    resumes the sessions the restart stopped."""

    def mod(self):
        spec = importlib.util.spec_from_file_location('agent_restart', ROOT / 'scripts/agent-restart.py')
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        return mod

    def test_up_builds_waits_saves_restarts_resumes(self):
        up = (ROOT / 'scripts/up.sh').read_text()
        steps = ['docker compose build', 'agent-restart.py wait', 'agent-restart.py save', 'docker compose up -d --remove-orphans',
                 'agent-restart.py resume']
        at = [up.index(x) for x in steps]
        self.assertEqual(at, sorted(at), steps)
        self.assertNotIn('up -d --build', up)

    def test_only_working_team_sessions_hold_the_restart(self):
        mod = self.mod()
        teams = [{'team': {'members': [{'sessionId': 'cc-aaaa1111'}, {'sessionId': 'cc-bbbb2222'}, {'sessionId': 'cc-cccc3333'}]}},
                 {'team': {'members': None}}]
        activity = {'agents': [{'agent': 'claude-2', 'sessions': [
            {'sessionId': 'aaaa1111', 'status': 'busy', 'title': 'Lead'},
            {'sessionId': 'bbbb2222', 'status': 'idle', 'shells': 2},
            {'sessionId': 'cccc3333', 'status': 'idle', 'shells': 0},
            {'sessionId': 'dddd4444', 'status': 'busy'},  # not in a team
        ]}]}
        self.assertEqual(mod.working(activity, mod.team_sessions(teams)), [
            'claude-2 aaaa1111 (Lead): in a turn', 'claude-2 bbbb2222 (untitled): 2 background shell(s)'])
        self.assertEqual(mod.working(activity, set()), [])

    def test_long_running_background_shells_do_not_hold_the_restart(self):
        mod = self.mod()
        now = 1_000_000
        members = {'aaaa1111', 'bbbb2222', 'cccc3333'}
        activity = {'agents': [{'agent': 'claude-1', 'sessions': [
            {'sessionId': 'aaaa1111', 'status': 'idle', 'shells': 1, 'shellsSince': now - 25 * 60},  # a poll loop
            {'sessionId': 'bbbb2222', 'status': 'idle', 'shells': 2, 'shellsSince': now - 60},  # a fresh build
            {'sessionId': 'cccc3333', 'status': 'idle', 'shells': 1},  # an older relay: age unknown
        ]}]}
        self.assertEqual(mod.working(activity, members, now=now, grace=10 * 60), [
            'claude-1 bbbb2222 (untitled): 2 background shell(s)', 'claude-1 cccc3333 (untitled): 1 background shell(s)'])

    def test_an_open_spawn_approval_holds_the_restart(self):
        # phei fails an approval that is open when it restarts ("ask again").
        mod = self.mod()
        task = {'id': 'k_1', 'status': 'approval', 'fromAgent': 'claude-2', 'title': 'research-platform !89 page-pins'}
        teams = [{'team': {'members': []}, 'tasks': [task, {'id': 'k_2', 'status': 'done', 'title': 'x'}]},
                 {'team': {'members': []}, 'tasks': [task]}]  # one team, seen twice
        self.assertEqual(mod.approvals(teams), ['claude-2: a spawn waits for your approval: research-platform !89 page-pins'])
        self.assertEqual(mod.approvals([{'tasks': None}]), [])

    def test_the_running_broker_is_reached_where_it_is_published(self):
        # make up reads .env before it recreates the broker: a new BROKER_BIND
        # is not where the running broker listens (2026-12-07: 0.0.0.0 vs
        # 192.0.2.4 saved no sessions, and none were resumed).
        mod = self.mod()
        values = {'BROKER_BIND': '0.0.0.0', 'BROKER_PORT': '8791'}
        self.assertEqual(mod.broker_base(values, lambda: '192.0.2.4:8791\n'), 'http://192.0.2.4:8791')
        self.assertEqual(mod.broker_base(values, lambda: '0.0.0.0:8791'), 'http://127.0.0.1:8791')
        self.assertEqual(mod.broker_base(values, lambda: '[::]:8791'), 'http://127.0.0.1:8791')
        self.assertEqual(mod.broker_base(values, lambda: ''), 'http://127.0.0.1:8791')  # not running: .env
        self.assertEqual(mod.broker_base({'BROKER_BIND': '10.0.0.5'}, lambda: ''), 'http://10.0.0.5:8791')

    def test_save_says_when_it_cannot_reach_the_broker(self):
        mod = self.mod()

        class Away:
            def call(self, path, body=None):
                raise OSError('connection refused')
        with tempfile.TemporaryDirectory() as tmp, mock.patch('sys.stderr', new_callable=io.StringIO) as err:
            self.assertEqual(mod.save(Away(), Path(tmp) / 's.json'), 0)
            self.assertIn('not be resumed', err.getvalue())

    def test_save_leaves_out_spawns_whose_task_is_finished(self):
        # 2026-12-08: a restart resumed 50 spawned sessions whose task was done.
        mod = self.mod()
        wt = '/src/research/research-operator.worktrees/'
        activity = {'agents': [{'agent': 'claude-3', 'sessions': [
            {'sessionId': 'lead', 'cwd': '/src'},
            {'sessionId': 'done', 'task': 'k_aaaaaaaaaaaaaaaa', 'cwd': wt + 'k_aaaaaaaaaaaaaaaa'},
            {'sessionId': 'failed', 'cwd': wt + 'k_bbbbbbbbbbbbbbbb/sub'},  # resumed by hand: no $PHEI_TASK
            {'sessionId': 'working', 'task': 'k_cccccccccccccccc', 'cwd': wt + 'k_cccccccccccccccc'},
            {'sessionId': 'gone', 'task': 'k_dddddddddddddddd', 'cwd': wt + 'k_dddddddddddddddd'},  # task unknown to phei
        ]}]}
        teams = [{'tasks': [{'id': 'k_aaaaaaaaaaaaaaaa', 'status': 'done'}, {'id': 'k_bbbbbbbbbbbbbbbb', 'status': 'failed'},
                            {'id': 'k_cccccccccccccccc', 'status': 'assigned'}]}, {'tasks': None}]

        class Fake:
            def __init__(self, teams):
                self.teams = teams

            def call(self, path, body=None):
                if path == '/api/phei/teams':
                    if self.teams is None:
                        raise OSError('phei is away')
                    return self.teams
                return activity
        with tempfile.TemporaryDirectory() as tmp, mock.patch('sys.stdout', new_callable=io.StringIO) as out:
            saved = Path(tmp) / 's.json'
            self.assertEqual(mod.save(Fake(teams), saved), 0)
            self.assertEqual(json.loads(saved.read_text()), [['claude-3', 'gone'], ['claude-3', 'lead'], ['claude-3', 'working']])
            self.assertIn('2 sessions whose team task is finished', out.getvalue())
            self.assertEqual(mod.save(Fake(None), saved), 0)  # without phei's tasks, all of them
            self.assertEqual(len(json.loads(saved.read_text())), 5)

    def test_no_broker_means_nothing_to_wait_for(self):
        mod = self.mod()
        broker = mod.Broker({'BROKER_TOKEN': 'x', 'BROKER_BIND': '127.0.0.1', 'BROKER_PORT': '1'})  # nothing answers
        self.assertEqual(mod.wait(broker, 1), 0)
        self.assertEqual(mod.wait(None, 0), 0)  # UP_WAIT=0 does not ask

    def test_resume_waits_for_fresh_reports_and_resumes_only_the_saved(self):
        mod = self.mod()
        old, new = '2026-12-06T20:00:00.123456789Z', '2026-12-06T22:00:00Z'
        since = mod.reported_at({'updated': '2026-12-06T21:00:00Z'})
        a, b, c = 'aaaa', 'bbbb', 'cccc'
        answers = [
            # The relay's last report from before the restart: still "running".
            {'agents': [{'agent': 'claude-1', 'updated': old, 'sessions': [{'sessionId': a}, {'sessionId': b}], 'restarted': []}]},
            # After it: a and b stopped, c too (stopped by an earlier restart, not saved).
            {'agents': [{'agent': 'claude-1', 'updated': new, 'sessions': [],
                         'restarted': [{'sessionId': a}, {'sessionId': b}, {'sessionId': c}]}]},
        ]
        posts = []

        class Fake:
            def call(self, path, body=None):
                if body is not None:
                    posts.append((path, body))
                    return {'ok': True}
                act = answers.pop(0) if len(answers) > 1 else json.loads(json.dumps(answers[0]))
                if not answers[1:]:  # the relay reports what it started
                    resumed = [x['session'] for _, x in posts]
                    for ag in act['agents']:
                        ag['sessions'] = [{'sessionId': s} for s in resumed]
                        ag['restarted'] = [r for r in ag['restarted'] if r['sessionId'] not in resumed]
                return act
        with tempfile.TemporaryDirectory() as tmp:
            saved = Path(tmp) / 's.json'
            saved.write_text(json.dumps([['claude-1', a], ['claude-1', b]]))
            self.assertEqual(mod.resume(Fake(), saved, budget=5, poll=0, since=since), 0)
        self.assertEqual(posts, [('/api/restarted/resume', {'agent': 'claude-1', 'session': a}),
                                 ('/api/restarted/resume', {'agent': 'claude-1', 'session': b})])

    def test_resume_tries_again_when_a_resumed_session_does_not_come_up(self):
        mod = self.mod()
        posts = []

        class Lossy:
            # The relay starts the session, but it ends at once the first time
            # (the first start after a container start was lost on 2026-12-07).
            def call(self, path, body=None):
                if body is not None:
                    posts.append(body['session'])
                    return {'ok': True}
                up = len(posts) > 1
                return {'agents': [{'agent': 'claude-1', 'updated': '2030-01-01T00:00:00Z',
                                    'sessions': [{'sessionId': 'aaaa'}] if up else [],
                                    'restarted': [] if up else [{'sessionId': 'aaaa'}]}]}
        with tempfile.TemporaryDirectory() as tmp:
            saved = Path(tmp) / 's.json'
            saved.write_text(json.dumps([['claude-1', 'aaaa']]))
            self.assertEqual(mod.resume(Lossy(), saved, budget=5, poll=0.01, since=0, retry=0.05), 0)
        self.assertEqual(posts, ['aaaa', 'aaaa'])

    def test_resume_reports_what_it_could_not_resume(self):
        mod = self.mod()

        class Never:
            def call(self, path, body=None):
                return {'agents': [{'agent': 'claude-1', 'updated': '2030-01-01T00:00:00Z', 'sessions': [], 'restarted': []}]}
        with tempfile.TemporaryDirectory() as tmp:
            saved = Path(tmp) / 's.json'
            saved.write_text(json.dumps([['claude-1', 'aaaa']]))
            self.assertEqual(mod.resume(Never(), saved, budget=0.05, poll=0.01, since=0), 1)
            saved.write_text('[]')
            self.assertEqual(mod.resume(Never(), saved), 0)
