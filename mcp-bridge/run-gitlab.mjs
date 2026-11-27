// Resolve the npm package's declared executable without assuming its layout.
// This runs exactly the locally installed @zereight/mcp-gitlab CLI.
import fs from 'node:fs';
import path from 'node:path';
import { spawn } from 'node:child_process';

const root = '/usr/local/lib/node_modules/@zereight/mcp-gitlab';
const pkg = JSON.parse(fs.readFileSync(path.join(root, 'package.json'), 'utf8'));
const declared = typeof pkg.bin === 'string' ? pkg.bin : Object.values(pkg.bin ?? {})[0];
if (!declared) throw new Error('Installed GitLab MCP package has no npm CLI binary');
const entrypoint = path.resolve(root, declared);
if (!entrypoint.startsWith(root + path.sep)) throw new Error('Invalid package binary path');
const child = spawn(process.execPath, [entrypoint], { stdio: 'inherit', env: process.env });
child.once('exit', (code, signal) => {
  if (signal) process.kill(process.pid, signal);
  else process.exit(code ?? 1);
});
for (const sig of ['SIGINT', 'SIGTERM']) {
  process.on(sig, () => child.kill(sig));
}
