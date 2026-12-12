import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

const home = process.env.HOME || '/home/node';
const filename = path.join(home, '.claude.json');
// With the stack MCP list mounted, the inbox relay applies it (and owns those
// entries); writing ~/.claude.json here as well would race with it.
const stackList = process.env.STACK_MCP_FILE || '/etc/claude-stack/mcp-servers.json';
if (fs.existsSync(stackList)) {
  console.log(`[bootstrap] MCP servers come from the stack list (${stackList}); the inbox relay applies it.`);
  // A local-model agent with the stack list (LOCAL_AGENT_ACCESS=shared) has no
  // Claude login: only mark onboarding done, and again if the relay's write of
  // the MCP list (read, change, rename) took it away meanwhile.
  if (process.env.STACK_LOCAL_MODEL === '1') {
    for (let i = 0; i < 5; i++) {
      let cur = {};
      try { cur = JSON.parse(fs.readFileSync(filename, 'utf8')); } catch { /* missing or mid-write */ }
      if (cur.hasCompletedOnboarding !== true) {
        cur.hasCompletedOnboarding = true;
        const temp = `${filename}.tmp-${process.pid}`;
        fs.writeFileSync(temp, `${JSON.stringify(cur, null, 2)}\n`, { mode: 0o600 });
        fs.renameSync(temp, filename);
      }
      await new Promise((r) => setTimeout(r, i < 4 ? 1000 : 0));
    }
  }
  process.exit(0);
}
let settings = {};
if (fs.existsSync(filename)) {
  try {
    settings = JSON.parse(fs.readFileSync(filename, 'utf8'));
  } catch (err) {
    console.error(`[bootstrap] Refusing to overwrite invalid ${filename}: ${err.message}`);
    process.exit(1);
  }
}
const mcps = settings.mcpServers ?? {};
const withBridgeAuth = { Authorization: 'Bearer ${MCP_GATEWAY_KEY}' };
const managed = {
  gitlab: {
    type: 'http', url: 'http://gitlab-mcp:8000/mcp', headers: withBridgeAuth,
  },
  sentry: {
    type: 'http', url: 'http://sentry-mcp:8000/mcp', headers: withBridgeAuth,
  },
  sonarqube: {
    type: 'http', url: 'http://sonarqube-mcp:8080/mcp',
    headers: { Authorization: 'Bearer ${SONARQUBE_TOKEN}' },
  },
  // phei: ask the human without blocking, report long work. Its questions show
  // in the stack inbox (broker/phei.go). X-Phei-Agent names this agent, as its
  // hooks do; phei mcp-headers names the Claude process, so team tools act as
  // the hook session that is in the team. exec: Claude Code runs the helper
  // and the hooks through sh -c, and dash stays the parent, so without it the
  // helper and each hook name a different, short-lived sh.
  phei: {
    type: 'http', url: 'http://phei:7777/mcp', headersHelper: 'exec phei mcp-headers',
    headers: { Authorization: 'Bearer ${PHEI_TOKEN}', 'X-Phei-Agent': '${PHEI_AGENT}' },
  },
  // In-agent Chrome. --no-sandbox: no-new-privileges blocks the user-namespace sandbox.
  'chrome-devtools-local': {
    type: 'stdio', command: 'chrome-devtools-mcp',
    args: ['--headless', '--isolated', '--chromeArg=--no-sandbox'],
  },
};
// phei replaced the session-broker's own MCP server (same tools): drop the old
// entry unless the user changed it.
const oldStack = {
  type: 'http', url: 'http://session-broker:8790/mcp',
  headers: { ...withBridgeAuth, 'X-Agent': process.env.STACK_AGENT_NAME || os.hostname() },
};
if (JSON.stringify(mcps.stack) === JSON.stringify(oldStack)) delete mcps.stack;
// The phei entry from before the headers helper, unchanged by the user: update it.
const { headersHelper: _, ...earlierPhei } = managed.phei;
if (JSON.stringify(mcps.phei) === JSON.stringify(earlierPhei)) mcps.phei = managed.phei;
// Through the broker, which shows the session's browser live in the web UI
// (broker/live.go); phei mcp-headers names the Claude process for it. The
// broker takes this agent's own hook token (BROKER_HOOK_TOKEN), not the
// gateway key, which earlier entries sent.
const withHookAuth = { Authorization: 'Bearer ${BROKER_HOOK_TOKEN}' };
const fallbackBrowsers = {
  playwright: {
    type: 'http', url: 'http://session-broker:8790/browser/playwright/mcp', headers: withHookAuth, headersHelper: 'exec phei mcp-headers',
  },
  'chrome-devtools': {
    type: 'http', url: 'http://session-broker:8790/browser/chrome-devtools/mcp', headers: withHookAuth, headersHelper: 'exec phei mcp-headers',
  },
};
// A local-model agent (claude-local-N) needs no login or onboarding. Fenced in
// (the default) it reaches only the broker and phei, so it gets phei and none of
// the other managed servers; with LOCAL_AGENT_ACCESS=shared (STACK_LOCAL_ACCESS)
// it is on the Claude agents' network and gets their servers.
const local = process.env.STACK_LOCAL_MODEL === '1';
const fenced = local && process.env.STACK_LOCAL_ACCESS !== 'shared';
if (local) settings.hasCompletedOnboarding = true;
if (fenced) {
  for (const name of [...Object.keys(managed), ...Object.keys(fallbackBrowsers)]) {
    if (name !== 'phei') delete mcps[name];
  }
  if (!Object.hasOwn(mcps, 'phei')) mcps.phei = managed.phei;
} else {
  for (const [name, value] of Object.entries(managed)) {
    // Do not clobber user modifications after first bootstrap.
    if (!Object.hasOwn(mcps, name)) mcps[name] = value;
  }
}
// The fallback entries of older images went straight to the browser containers:
// unchanged by the user, they move to the broker too.
const olderBrowsers = {
  playwright: { type: 'http', url: 'http://playwright-mcp:8931/mcp' },
  'chrome-devtools': { type: 'http', url: 'http://chrome-devtools-mcp:8000/mcp', headers: withBridgeAuth },
};
if (!fenced) {
  for (const [name, value] of Object.entries(fallbackBrowsers)) {
    if (!Object.hasOwn(mcps, name) || JSON.stringify(mcps[name]) === JSON.stringify(olderBrowsers[name])) mcps[name] = value;
  }
}
// The broker's hook listener no longer takes the gateway key: entries for it
// that send it get this agent's hook token instead, whatever else they say.
for (const value of Object.values(mcps)) {
  if (value && typeof value.url === 'string' && value.url.startsWith('http://session-broker:8790/')
      && value.headers?.Authorization === withBridgeAuth.Authorization) {
    value.headers = { ...value.headers, ...withHookAuth };
  }
}
// Entries from before exec named an sh instead of the Claude process: update
// the helper, whatever else the user changed.
for (const value of Object.values(mcps)) {
  if (value && value.headersHelper === 'phei mcp-headers') value.headersHelper = 'exec phei mcp-headers';
}
// marathon: report_turn at the end of a turn (agents/turn-mcp.py, read by the
// broker from the PostToolUse hook). stdio, so every agent has it, local ones too.
if (!Object.hasOwn(mcps, 'marathon')) mcps.marathon = { type: 'stdio', command: 'stack-turn-mcp' };
settings.mcpServers = mcps;
const temp = `${filename}.tmp-${process.pid}`;
fs.writeFileSync(temp, `${JSON.stringify(settings, null, 2)}\n`, { mode: 0o600 });
fs.renameSync(temp, filename);
fs.chmodSync(filename, 0o600);
console.log(fenced ? '[bootstrap] Local-model agent: registered phei and marathon only.' : '[bootstrap] Registered phei, marathon, GitLab, Sentry, SonarQube, local Chrome DevTools, Playwright and Chrome DevTools through the broker.');
