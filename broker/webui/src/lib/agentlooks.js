import { useSyncExternalStore } from "react";

// The agents' names and icons (broker/agentlook.go), from /api/activity, for
// every AgentChip on every page: App feeds them in as activity arrives.
let looks = {}; // agent -> {name, icon, from}
const subs = new Set();

export function setAgentLooks(agents) {
  const next = {};
  for (const a of agents || []) if (a?.agent && a.look) next[a.agent] = a.look;
  if (JSON.stringify(next) === JSON.stringify(looks)) return;
  looks = next;
  for (const fn of subs) fn();
}

const subscribe = (fn) => { subs.add(fn); return () => subs.delete(fn); };

// useAgentLook: {name, icon, from} of agent ({} when none is set).
export function useAgentLook(agent) {
  return useSyncExternalStore(subscribe, () => looks[agent] || NONE, () => NONE);
}
const NONE = {};
