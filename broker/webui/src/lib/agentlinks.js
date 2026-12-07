// Links in the web terminal: URLs that point at an agent's own ports, and
// absolute file paths the agent printed.

const LOCAL = new Set(["localhost", "127.0.0.1", "0.0.0.0", "[::1]"]);

// rewriteAgentURL turns a local URL of an agent into the URL the user's browser
// can reach: <page scheme>//<page hostname>:<host port><path>. ports is the
// agent's list [{port, host}] from /api/ports; page is {protocol, hostname}.
// Returns {url}, {notice} (a local port that is not forwarded), or null (leave
// the URL alone).
export function rewriteAgentURL(uri, agent, ports, page) {
  if (!ports || !ports.length) return null;
  let u;
  try { u = new URL(uri); } catch { return null; }
  if (u.protocol !== "http:" && u.protocol !== "https:") return null;
  if (!LOCAL.has(u.hostname) && u.hostname !== agent) return null;
  const port = Number(u.port || (u.protocol === "https:" ? 443 : 80));
  const hit = ports.find((p) => p.port === port);
  if (hit) return { url: `${page.protocol}//${page.hostname}:${hit.host}${u.pathname}${u.search}${u.hash}` };
  const all = ports.map((p) => p.port);
  const lo = Math.min(...all), hi = Math.max(...all);
  return { notice: `Port ${port} is not forwarded; agent ports: ${lo === hi ? lo : `${lo}–${hi}`}` };
}

// portLinkHref is where a link in an agent's message goes: a URL of the agent's
// own machine (localhost, 127.0.0.1, its own name) goes through the broker,
// which sends the browser on to the host port that reaches it (a forwarded
// port, or a spare one it lends). Other URLs stay as they are.
export function portLinkHref(href, agent) {
  if (!agent) return href;
  let u;
  try { u = new URL(href); } catch { return href; }
  if (u.protocol !== "http:" && u.protocol !== "https:") return href;
  if (!LOCAL.has(u.hostname) && !/^127\./.test(u.hostname) && u.hostname !== agent) return href;
  return `/port-link?${new URLSearchParams({ agent, url: href })}`;
}

const TRAILING = ".,;:)]}'\"";
const stripTrailing = (s) => { while (s.length > 1 && TRAILING.includes(s[s.length - 1])) s = s.slice(0, -1); return s; };

// findPaths finds absolute paths in one line of terminal text. A path starts
// with "/" after the line start, a space or one of ('" ; a space ends it, so
// paths with spaces are not linked. An optional :line or :line:col follows.
// start is the index of the "/", end the index after the last character.
export function findPaths(line) {
  const out = [];
  const re = /\/(?:[^\s:'"`<>|()[\]{}]|:(?=\d))+/g;
  let m;
  while ((m = re.exec(line))) {
    const before = m.index === 0 ? " " : line[m.index - 1];
    if (!/[\s('"]/.test(before)) continue;
    const text = stripTrailing(m[0]);
    if (text.startsWith("//")) continue;
    const end = m.index + text.length;
    const loc = /^(\/.*?):(\d+)(?::(\d+))?$/.exec(text);
    if (!loc) { out.push({ start: m.index, end, path: text }); continue; }
    const hit = { start: m.index, end, path: loc[1], line: Number(loc[2]) };
    if (loc[3] !== undefined) hit.col = Number(loc[3]);
    out.push(hit);
  }
  return out;
}

// viewerHref is the link to the file viewer page.
export function viewerHref(agent, path, line) {
  const q = new URLSearchParams({ agent, path });
  return `/view.html?${q}${line ? `#L${line}` : ""}`;
}
