// Copies the dateo tokens and IBM Plex from the @dateo/tokens package into public/vendor/dateo/,
// where the web UI and the broker's own error pages load them (/vendor/dateo/tokens.css).
// Runs before dev, build and test; the copy is build output and not in git.
import { copyFileSync, mkdirSync, readdirSync, rmSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, join } from 'node:path';

const require = createRequire(import.meta.url);
const dist = dirname(require.resolve('@dateo/tokens/tokens.css'));
const out = new URL('../public/vendor/dateo/', import.meta.url).pathname;
rmSync(out, { recursive: true, force: true });
mkdirSync(join(out, 'fonts'), { recursive: true });
copyFileSync(join(dist, 'tokens.css'), join(out, 'tokens.css'));
for (const f of readdirSync(join(dist, 'fonts'))) copyFileSync(join(dist, 'fonts', f), join(out, 'fonts', f));
