// The team board's model (pages/Teams.jsx, components/teamboard.jsx): a
// team's sessions as a tree (the leader, the members, the sessions the leader
// spawned under it), what each does now, and who talks to whom, from phei's
// team view, the agents' activity and the agents' conversation.

import { currentStep } from "@/lib/sessions";
import { spawnedTask } from "@/lib/teams";

export const shortId = (sid) => String(sid || "").replace(/^cc-/, "").slice(0, 8);

// state of a session for the dot: working, waiting (for you), idle, ended.
function stateOf(act, peer) {
  if (act) {
    if (act.status === "waiting" || (act.waiting && act.waiting !== "idle")) return "waiting";
    if (act.status === "busy" || act.shells > 0) return "working";
    return "idle";
  }
  const s = peer?.info?.state;
  return s === "working" || s === "waiting" || s === "idle" ? s : "ended";
}

// teamRoster: the team's sessions, the leader first and the sessions it
// spawned right under it (depth 1), then the other members.
// [{sid, uuid, agent, role, title, state, step, task, spawned, depth, sent, received, last}]
export function teamRoster(view, activity, messages = []) {
  const acts = new Map();
  for (const a of activity?.agents || []) for (const s of a.sessions || []) if (s.sessionId) acts.set(`cc-${s.sessionId}`, s);
  const peers = new Map((view?.peers || []).map((p) => [p.sessionId, p]));
  const count = (sid) => {
    let sent = 0, received = 0, last = "";
    for (const m of messages) {
      if (m.fromSession === sid) sent++;
      if (m.toSession === sid) received++;
      if ((m.fromSession === sid || m.toSession === sid) && m.created > last) last = m.created;
    }
    return { sent, received, last };
  };
  const rows = (view?.team?.members || []).map((m) => {
    const act = acts.get(m.sessionId), peer = peers.get(m.sessionId), task = spawnedTask(view, m.sessionId);
    return {
      sid: m.sessionId, uuid: m.sessionId.replace(/^cc-/, ""), agent: m.agent, role: m.role,
      title: act?.title || peer?.run?.title || act?.prompt || "", state: stateOf(act, peer),
      step: currentStep(act), task: task?.title || "", spawned: !!task, live: !!act, ...count(m.sessionId),
    };
  });
  const leader = rows.find((r) => r.role === "leader");
  const spawned = rows.filter((r) => r !== leader && r.spawned);
  const others = rows.filter((r) => r !== leader && !r.spawned);
  return [
    ...(leader ? [{ ...leader, depth: 0 }] : []),
    ...spawned.map((r) => ({ ...r, depth: leader ? 1 : 0 })),
    ...others.map((r) => ({ ...r, depth: 0 })),
  ];
}

// talkPairs: who wrote to whom, newest first. "" is you.
// [{key, from, fromAgent, to, toAgent, count, kinds: {task: 2, …}, last}]
export function talkPairs(messages = []) {
  const pairs = new Map();
  for (const m of messages) {
    const key = `${m.fromSession || ""}>${m.toSession}`;
    const p = pairs.get(key) || { key, from: m.fromSession || "", fromAgent: m.fromAgent || "", to: m.toSession, toAgent: m.toAgent || "", count: 0, kinds: {}, last: "" };
    p.count++;
    p.kinds[m.kind] = (p.kinds[m.kind] || 0) + 1;
    if (m.created > p.last) p.last = m.created;
    pairs.set(key, p);
  }
  return [...pairs.values()].sort((a, b) => (a.last < b.last ? 1 : -1));
}

// matches: does message m pass the board's filter (a session, or a pair key)?
export function matches(m, filter) {
  if (!filter) return true;
  if (filter.pair) return `${m.fromSession || ""}>${m.toSession}` === filter.pair;
  return m.fromSession === filter.session || m.toSession === filter.session;
}
