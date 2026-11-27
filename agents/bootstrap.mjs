import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

const home = process.env.HOME || '/home/node';
const filename = path.join(home, '.claude.json');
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
  // The stack's own MCP server (session-broker): ask the human without blocking,
  // report long work. X-Agent names this agent, as on the inbox hooks.
  stack: {
    type: 'http', url: 'http://session-broker:8790/mcp',
    headers: { ...withBridgeAuth, 'X-Agent': process.env.STACK_AGENT_NAME || os.hostname() },
  },
  'cgc-mcp': { type: 'sse', url: process.env.CGC_MCP_URL },
  'graphify-mcp': { type: 'sse', url: process.env.GRAPHIFY_MCP_URL },
  // In-agent Chrome. --no-sandbox: no-new-privileges blocks the user-namespace sandbox.
  'chrome-devtools-local': {
    type: 'stdio', command: 'chrome-devtools-mcp',
    args: ['--headless', '--isolated', '--chromeArg=--no-sandbox'],
  },
};
for (const [name, value] of Object.entries(managed)) {
  // Do not clobber user modifications after first bootstrap.
  if (!Object.hasOwn(mcps, name)) mcps[name] = value;
}
const fallbackBrowsers = {
  playwright: { type: 'http', url: 'http://playwright-mcp:8931/mcp' },
  'chrome-devtools': {
    type: 'http', url: 'http://chrome-devtools-mcp:8000/mcp', headers: withBridgeAuth,
  },
};
const installedPlugin = fs.existsSync(path.join(home, '.claude', '.docker-browser-plugin-installed'));
if (!installedPlugin) {
  for (const [name, value] of Object.entries(fallbackBrowsers)) {
    if (!Object.hasOwn(mcps, name)) mcps[name] = value;
  }
} else {
  // Remove entries inserted by a previous fallback if we now have the plugin.
  for (const [name, value] of Object.entries(fallbackBrowsers)) {
    if (JSON.stringify(mcps[name]) === JSON.stringify(value)) delete mcps[name];
  }
}
settings.mcpServers = mcps;
const temp = `${filename}.tmp-${process.pid}`;
fs.writeFileSync(temp, `${JSON.stringify(settings, null, 2)}\n`, { mode: 0o600 });
fs.renameSync(temp, filename);
fs.chmodSync(filename, 0o600);
console.log(`[bootstrap] Registered the stack inbox, GitLab, Sentry, SonarQube, CGC, Graphify, local Chrome DevTools (${installedPlugin ? 'browser plugin' : 'browser MCP fallback'}).`);
