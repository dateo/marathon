#!/usr/bin/env python3
"""Smoke tests requiring only Python, bash and optionally PyYAML."""
import importlib.util
import json
import os
import re
from pathlib import Path
import subprocess
import tempfile
import unittest
import unittest.mock

ROOT = Path(__file__).resolve().parents[1]
module_spec = importlib.util.spec_from_file_location('claude_identity', ROOT / 'agents/claude-identity.py')
identity_module = importlib.util.module_from_spec(module_spec)
module_spec.loader.exec_module(identity_module)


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
            self.assertEqual(identity_module.identity(home=home)['label'], 'claude')
            (home / '.claude.json').write_text(json.dumps({'oauthAccount': {
                'emailAddress': 'danger\x1b]1337;evil#(curl)' }}))
            label = identity_module.identity(home=home)['label']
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
        for i in range(1, 6):
            service = compose['services'][f'claude-{i}']
            self.assertEqual(service['extends']['service'], 'agent-base')
            self.assertEqual(service['environment']['AGENT_ID'], f'agent-{i}')
            self.assertIn(f'instances-{i}', service['profiles'])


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

class DocsTests(unittest.TestCase):
    def test_mermaid_blocks_have_no_semicolons(self):
        # Mermaid ends a statement at ';', so one inside a label or message breaks
        # the whole diagram on GitHub ("Parse error ... got ','").
        found = []
        for path in sorted((ROOT / 'docs').rglob('*.md')) + [ROOT / 'README.md']:
            for block in re.findall(r'```mermaid\n(.*?)```', path.read_text(), re.S):
                found += [f'{path.relative_to(ROOT)}: {line.strip()}' for line in block.splitlines() if ';' in line]
        self.assertEqual(found, [], 'use a comma or a new line instead of ";" in Mermaid')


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
        self.assertEqual(phei['networks'], ['mcp-net'])
        self.assertIn('phei_state:/var/lib/phei', phei['volumes'])
        config = [m for m in phei['volumes'] if isinstance(m, dict) and m.get('target') == '/etc/phei/phei.yaml']
        self.assertEqual(len(config), 1)
        self.assertTrue(config[0]['read_only'])
        # A missing config must fail loudly, not turn into an empty directory.
        self.assertFalse(config[0]['bind']['create_host_path'])
        self.assertIn('phei_state', compose['volumes'])

    def test_agents_know_phei_under_their_own_name_and_token(self):
        compose = self.compose()
        for i in range(1, 6):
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
                'BROKER_OIDC_ALLOW_EMAILS', 'BROKER_OIDC_ALLOW_GROUPS', 'BROKER_OIDC_ALLOW_ROLES', 'BROKER_OIDC_ONLY', 'BROKER_OIDC_SESSION_HOURS', 'BROKER_OIDC_SCOPES']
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
            env.write_text('USER_NAME=dev\nPHEI_TOKEN_2=phei_kept\n')
            out = Path(tmp) / 'phei' / 'phei.yaml'
            run = lambda: subprocess.run(['python3', str(ROOT / 'scripts/phei-config.py'), str(env), str(out)],
                                         capture_output=True, text=True, check=True)
            run()
            values = dict(l.split('=', 1) for l in env.read_text().splitlines() if '=' in l)
            # Missing tokens and the secret are made; an existing token is kept.
            self.assertEqual(values['PHEI_TOKEN_2'], 'phei_kept')
            for key in ['PHEI_SECRET', 'PHEI_BROKER_TOKEN'] + [f'PHEI_TOKEN_{i}' for i in range(1, 6)]:
                self.assertTrue(values[key], key)
            config = yaml.safe_load(out.read_text())
            self.assertEqual(config['listen'], '0.0.0.0:7777')
            self.assertEqual(config['secret'], values['PHEI_SECRET'])
            self.assertEqual(config['state_file'], '/var/lib/phei/phei.db')
            (user,) = config['users']
            self.assertEqual(user['id'], 'dev')
            want = sorted(hashlib.sha256(values[k].encode()).hexdigest()
                          for k in [f'PHEI_TOKEN_{i}' for i in range(1, 6)])
            self.assertEqual(sorted(user['token_sha256']), want)
            self.assertNotIn('phei_kept', out.read_text())
            # Running again changes nothing.
            before = (env.read_text(), out.read_text())
            run()
            self.assertEqual(before, (env.read_text(), out.read_text()))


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
        self.assertEqual(len(user['token_sha256']), 5)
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
            self.assertEqual(sorted(user['token_sha256']), sorted(sha(f'PHEI_TOKEN_{i}') for i in range(1, 6)))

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
        for i in range(1, 6):  # agents never hold it
            self.assertNotIn('PHEI_SPAWN_TOKEN', compose['services'][f'claude-{i}']['environment'])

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
        self.assertEqual(mcps['phei'], {'type': 'http', 'url': 'http://phei:7777/mcp', 'headersHelper': 'phei mcp-headers', 'headers': {
            'Authorization': 'Bearer ${PHEI_TOKEN}', 'X-Phei-Agent': '${PHEI_AGENT}'}})

    def test_bootstrap_adds_the_headers_helper_to_the_earlier_phei_entry(self):
        earlier = {'type': 'http', 'url': 'http://phei:7777/mcp', 'headers': {
            'Authorization': 'Bearer ${PHEI_TOKEN}', 'X-Phei-Agent': '${PHEI_AGENT}'}}
        self.assertEqual(self.bootstrap({'mcpServers': {'phei': earlier}})['phei']['headersHelper'], 'phei mcp-headers')

    def test_stack_mcp_list_links_phei_mcp_to_the_hook_session(self):
        servers = {s['name']: s for s in json.loads((ROOT / 'config/mcp-servers.default.json').read_text())['servers']}
        self.assertEqual(servers['phei']['config']['headersHelper'], 'phei mcp-headers')

    def test_bootstrap_replaces_the_old_stack_entry_but_keeps_edited_ones(self):
        old = {'type': 'http', 'url': 'http://session-broker:8790/mcp',
               'headers': {'Authorization': 'Bearer ${MCP_GATEWAY_KEY}', 'X-Agent': 'claude-1'}}
        mcps = self.bootstrap({'mcpServers': {'stack': old}})
        self.assertNotIn('stack', mcps)
        self.assertIn('phei', mcps)
        edited = dict(old, url='http://elsewhere:1/mcp')
        self.assertEqual(self.bootstrap({'mcpServers': {'stack': edited}})['stack'], edited)

    def hooks(self):
        return json.loads((ROOT / 'agents/managed-settings.json').read_text())['hooks']

    @staticmethod
    def commands(entries):
        return [' '.join([h['command']] + h.get('args', [])) for e in entries for h in e['hooks']]

    def test_permission_prompts_and_questions_go_to_phei_and_the_inbox(self):
        hooks = self.hooks()
        self.assertEqual(self.commands(hooks['PermissionRequest']), ['stack-inbox-hook', 'phei hook --wait 55m'])
        for h in hooks['PermissionRequest'][0]['hooks']:
            self.assertEqual(h['timeout'], 3600)
        # The inbox waits on AskUserQuestion before the terminal shows it; phei
        # takes it through PermissionRequest.
        ask = [e for e in hooks['PreToolUse'] if e['matcher'] == 'AskUserQuestion']
        self.assertEqual(self.commands(ask), ['stack-inbox-hook'])
        self.assertEqual(ask[0]['hooks'][0]['timeout'], 3600)
        self.assertEqual(self.commands([e for e in hooks['PreToolUse'] if e['matcher'] == '*']), ['phei hook'])
        for event in ('SessionStart', 'StopFailure', 'PreCompact'):
            self.assertEqual(self.commands(hooks[event]), ['phei hook'], event)

    def test_broker_hooks_activity_finished_turns_and_the_relay(self):
        hooks = self.hooks()
        for event in ('PostToolUse', 'Stop', 'UserPromptSubmit', 'SessionEnd'):
            cmds = self.commands(hooks[event])
            self.assertIn('stack-inbox-hook', cmds, event)
            self.assertTrue(any(c.startswith('phei hook') for c in cmds), event)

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
        return mod, calls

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
