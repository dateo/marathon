import { Hand, Hourglass, ListChecks, LoaderCircle, Sparkles, Unplug } from "lucide-react";

// A session's state, the same on every page (Sessions, the conversation, the
// Agents page, the team board): from the agent's activity report for the
// session (act: status, waiting, waitingOpen, shells) and whether it runs.
//
//   needs-you    a decision, question or startup dialog in the inbox, or a question on its screen
//   interrupted  it ended while background commands ran and does not continue by itself
//   open-points  its turn finished with a "Still open:" list
//   working      a turn runs
//   background   the turn finished, background shells still run; it continues when they end
//   new          it started and has no prompt yet
//   idle         the turn finished, it waits for the next prompt
//   ended        it no longer runs
//
// group is what a dot or a face needs: waiting (for you), working, idle, ended.
export const SESSION_STATES = {
  "needs-you": { word: "Needs you", tone: "warning", Icon: Hand, group: "waiting" },
  interrupted: { word: "Interrupted", tone: "danger", Icon: Unplug, group: "waiting" },
  "open-points": { word: "Open points", tone: "warning", Icon: ListChecks, group: "waiting" },
  working: { word: "Working", tone: "info", Icon: LoaderCircle, spin: true, group: "working" },
  background: { word: "Background", tone: "info", Icon: Hourglass, group: "working" },
  new: { word: "New", tone: "info", Icon: Sparkles, group: "idle" },
  idle: { word: "Idle", tone: "success", group: "idle" },
  ended: { word: "Ended", tone: "neutral", group: "ended" },
};

const ASKS = new Set(["permission", "question", "ask", "dialog"]);

export function sessionStateKey(act, { live = !!act, pending = false } = {}) {
  const w = act?.waiting;
  if (ASKS.has(w)) return "needs-you";
  if (w === "interrupted") return "interrupted";
  if (w === "idle" && act.waitingOpen > 0) return "open-points";
  if (!live) return "ended";
  if (pending) return "new";
  if (act?.status === "waiting") return "needs-you";
  if (act?.status === "busy") return "working";
  if (act?.shells > 0) return "background";
  return "idle";
}

// sessionState: the key with its word, tone and icon; open points are counted.
export function sessionState(act, opts) {
  const key = sessionStateKey(act, opts);
  const st = { key, ...SESSION_STATES[key] };
  if (key === "open-points") st.word = act.waitingOpen === 1 ? "1 open point" : `${act.waitingOpen} open points`;
  return st;
}
