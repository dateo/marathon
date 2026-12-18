import { useSyncExternalStore } from "react";

// The agents' names and icons (broker/agentlook.go), from /api/activity, for
// every AgentChip on every page: App feeds them in as activity arrives.
// Also which agents are local-model agents: they have no terminal in the
// web UI (only their conversation), so no page links them to tmux.
let looks = {}; // agent -> {name, icon, from}
let locals = new Set();
const subs = new Set();

export function setAgentLooks(agents) {
  const next = {};
  for (const a of agents || []) if (a?.agent && a.look) next[a.agent] = a.look;
  locals = new Set((agents || []).filter((a) => a?.local).map((a) => a.agent));
  if (JSON.stringify(next) === JSON.stringify(looks)) return;
  looks = next;
  for (const fn of subs) fn();
}

// agentName: the name set for agent on the Agents page, else its id (outside React).
export const agentName = (agent) => looks[agent]?.name || agent;

// isLocalAgent: whether agent runs on your own model server (no terminal).
export const isLocalAgent = (agent) => locals.has(agent);

const subscribe = (fn) => { subs.add(fn); return () => subs.delete(fn); };

// useAgentLook: {name, icon, from} of agent ({} when none is set).
export function useAgentLook(agent) {
  return useSyncExternalStore(subscribe, () => looks[agent] || NONE, () => NONE);
}
const NONE = {};
