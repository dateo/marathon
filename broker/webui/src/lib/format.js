// Content rules: units with a non-breaking space, relative times in lists with
// the absolute time (and zone) on hover, compact counts.
const NBSP = " ";

export const absFmt = new Intl.DateTimeFormat(undefined, {
  year: "numeric", month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", second: "2-digit", timeZoneName: "short",
});
export const timeFmt = new Intl.DateTimeFormat(undefined, { timeStyle: "medium" });

export function rel(date) {
  const s = Math.max(1, (Date.now() - new Date(date).getTime()) / 1000);
  if (s < 60) return `${Math.round(s)}${NBSP}s`;
  const m = s / 60;
  if (m < 60) return `${Math.round(m)}${NBSP}min`;
  const h = m / 60;
  if (h < 48) return `${Math.floor(h)}${NBSP}h`;
  return `${Math.floor(h / 24)}${NBSP}days`;
}

export function until(date) {
  const s = Math.max(0, (new Date(date).getTime() - Date.now()) / 1000);
  return s < 60 ? `${Math.round(s)}${NBSP}s` : `${Math.round(s / 60)}${NBSP}min`;
}

export function compact(n) {
  if (!n) return "0";
  if (n >= 1e6) return `${(n / 1e6).toFixed(1)}${NBSP}M`;
  if (n >= 1e4) return `${Math.round(n / 1e3)}${NBSP}k`;
  return n.toLocaleString();
}

export function plural(n, noun) {
  return `${n.toLocaleString()} ${noun}${n === 1 ? "" : "s"}`;
}

// claude-N is chart-N, everywhere (TUI, web, tmux bar); the local-model agents
// claude-local-N follow the five as chart-6 … chart-8, so they never share a colour.
export function agentNumber(agent) {
  const local = String(agent || "").match(/local-(\d+)$/);
  if (local) return 6 + ((parseInt(local[1], 10) - 1) % 3);
  const m = String(agent || "").match(/(\d+)$/);
  return m ? ((parseInt(m[1], 10) - 1) % 8) + 1 : 8;
}

export const shortPath = (p) => String(p || "").replace(/^\/home\/[^/]+\/src\/[^/]+\//, "").replace(/^\/home\/[^/]+/, "~");

// Money and shares through Intl in the reader's locale (Interface rules).
const usdFmt = new Intl.NumberFormat(undefined, { style: "currency", currency: "USD" });
const usdWhole = new Intl.NumberFormat(undefined, { style: "currency", currency: "USD", maximumFractionDigits: 0 });
const usdTick = new Intl.NumberFormat(undefined, { style: "currency", currency: "USD", notation: "compact", maximumFractionDigits: 1 });
const pctFmt = new Intl.NumberFormat(undefined, { style: "percent", maximumFractionDigits: 0 });

export function usd(n) {
  if (!n) return usdFmt.format(0);
  if (n < 0.01) return `<${NBSP}${usdFmt.format(0.01)}`;
  return n >= 1000 ? usdWhole.format(n) : usdFmt.format(n);
}
export const usdExact = (n) => new Intl.NumberFormat(undefined, { style: "currency", currency: "USD", maximumFractionDigits: 4 }).format(n || 0);
export const usdAxis = (n) => (n < 1 && n > 0 ? usdFmt.format(n) : usdTick.format(n));
export const pct = (share) => pctFmt.format(share || 0);

// "2 h 10 min", "3 days": time until a reset.
export function untilLong(date) {
  const m = Math.max(0, Math.round((new Date(date).getTime() - Date.now()) / 60000));
  if (m < 60) return `${m}${NBSP}min`;
  if (m < 48 * 60) return `${Math.floor(m / 60)}${NBSP}h${m % 60 ? ` ${m % 60}${NBSP}min` : ""}`;
  return `${Math.round(m / 1440)}${NBSP}days`;
}

// A conversation's route, #/chat/<agent>/<session>?from=<page>. from is the page
// its back arrow returns to: the current one by default. Going from one
// conversation to another keeps the first one's from, so back still leads to
// the page the conversations were opened from.
export function chatHash(agent, session, from = location.hash) {
  let back = (from || "").replace(/^\//, "");
  if (back.startsWith("#/chat/")) back = new URLSearchParams(back.split("?")[1] || "").get("from") || "";
  const path = `#/chat/${agent}/${session}`;
  return back.startsWith("#/") ? `${path}?${new URLSearchParams({ from: back })}` : path;
}

// An agent's tmux inside the web UI: #/terminal/<agent>?pane=%N&back=<page>.
// The page frames the terminal's own document (terminalFrame), so the
// navigation stays beside it. back is the page Back returns to ("#/…").
// mode "login": the terminal runs claude auth login instead of attaching tmux.
export function termLink(agent, pane, back, mode) {
  const p = new URLSearchParams();
  if (pane) p.set("pane", pane);
  const b = (back || "").replace(/^\//, "");
  if (b.startsWith("#/") && !b.startsWith("#/terminal/")) p.set("back", b);
  if (mode) p.set("mode", mode);
  const q = p.toString();
  return `#/terminal/${encodeURIComponent(agent)}${q ? `?${q}` : ""}`;
}

// terminalFrame: the terminal's own document (terminal-main.jsx), which alone
// may use inline styles (xterm.js), for the frame on #/terminal/….
export function terminalFrame(agent, pane, back, mode) {
  const p = new URLSearchParams({ agent, back: `/${back || "#/agents"}`, embed: "1" });
  if (pane) p.set("pane", pane);
  if (mode) p.set("mode", mode);
  return `/terminal.html#${p}`;
}
