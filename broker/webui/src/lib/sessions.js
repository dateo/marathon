// The running sessions of all agents as one list, and the sessions used most
// recently (per browser, in localStorage) for the session switcher.

const MRU_KEY = "stack.mru";
const MRU_MAX = 30;

// flattenSessions turns /api/activity into [{agent, sessionId, pane, title,
// status, waiting, since, started, key}], agents by name, sessions by start
// time (byAge).
// A finished turn ("idle" inbox item) waits only when it lists open points, as
// on the Agents page; one that ended while background shells still run works on.
// A question or dialog on its screen (Claude Code's "waiting") waits, shells or not.
// currentStep is a session's step while its work goes on (working, waiting on
// background shells or for the user); a finished turn shows none.
export function currentStep(s) {
  return s && (s.status === "busy" || s.status === "waiting" || s.shells > 0) ? s.step || "" : "";
}

// Sessions keep their place: agent by agent (claude-2 before claude-10), then
// by age, the oldest first. Never by activity, which would move them around.
export const byAgent = (a, b) => a.agent.localeCompare(b.agent, "en", { numeric: true });
export const byAge = (x, y) => (x.started || 0) - (y.started || 0) || x.sessionId.localeCompare(y.sessionId);

export function flattenSessions(activity) {
  const agents = [...(activity?.agents || [])].sort(byAgent);
  return agents.flatMap((a) => (a.sessions || [])
    .filter((s) => s.sessionId)
    .sort(byAge)
    .map((s) => {
      const background = s.shells > 0, onScreen = s.status === "waiting";
      return {
        agent: a.agent, sessionId: s.sessionId, pane: s.pane || "",
        title: s.title || s.prompt || "untitled", step: currentStep(s),
        status: onScreen ? "waiting" : background ? "busy" : s.status || "",
        waiting: s.waiting === "idle" && !(s.waitingOpen > 0) ? (onScreen ? "terminal" : "") : s.waiting || (onScreen ? "terminal" : ""),
        since: s.since || 0, started: s.started || 0, key: `${a.agent}/${s.sessionId}`,
      };
    }));
}

export function readMru() {
  try {
    const v = JSON.parse(localStorage.getItem(MRU_KEY) || "[]");
    return Array.isArray(v) ? v.filter((k) => typeof k === "string") : [];
  } catch { return []; }
}

// touchMru records a session as used: first in the list, once, at most 30.
export function touchMru(key) {
  const next = [key, ...readMru().filter((k) => k !== key)].slice(0, MRU_MAX);
  try { localStorage.setItem(MRU_KEY, JSON.stringify(next)); } catch { /* storage blocked: order falls back */ }
}

// orderByMru puts the used sessions first, most recent first, then the rest as given.
export function orderByMru(sessions, mru) {
  const rank = new Map(mru.map((k, i) => [k, i]));
  const used = sessions.filter((s) => rank.has(s.key)).sort((a, b) => rank.get(a.key) - rank.get(b.key));
  return [...used, ...sessions.filter((s) => !rank.has(s.key))];
}

// toolWords: the step a session runs now, in words. Relays that know it send
// the step's title ("Opened …", "Ran the tests"); older ones only the tool's
// name and a detail, which reads better without the mcp__server__ prefix.
export function toolWords(tool) {
  if (!tool) return "";
  if (tool.title) return tool.title;
  const m = /^mcp__(.+?)__(.+)$/.exec(tool.name || "");
  const name = m ? `${m[2].replace(/^browser_/, "").replace(/_/g, " ")} (${m[1]})` : tool.name || "";
  return tool.detail ? `${name} · ${tool.detail}` : name;
}

// toolFor: how long the current step has run, said from ten seconds on.
export function toolFor(tool, now = Date.now()) {
  const at = tool?.at ? Date.parse(tool.at) : NaN;
  if (!Number.isFinite(at)) return "";
  const s = Math.floor((now - at) / 1000);
  if (s < 10) return "";
  return s < 60 ? `for ${s} s` : s < 3600 ? `for ${Math.floor(s / 60)} min` : `for ${Math.floor(s / 3600)} h ${Math.floor((s % 3600) / 60)} min`;
}
