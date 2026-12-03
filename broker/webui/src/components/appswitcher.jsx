import { useEffect, useRef } from "react";
import { SessionRail, Switcher } from "@/components/switcher";
import { flattenSessions, touchMru } from "@/lib/sessions";
import { chatHash, termLink } from "@/lib/format";
import { useTeams } from "@/lib/teams";
import { isLocalAgent } from "@/lib/agentlooks";

// The session switcher in the main app: a rail beside the chat view, and the
// switch keys (Alt+`, Alt+K, Alt+↑/↓) on every page. A switch opens the chat
// from the chat view, else the terminal when the session runs in tmux.

export function openTarget(s, page, hash) {
  const chat = { hash: chatHash(s.agent, s.sessionId, hash) };
  if (page === "chat" || !s.pane || isLocalAgent(s.agent)) return chat;
  return { href: termLink(s.agent, s.pane, `/${hash || "#/agents"}`) };
}

function go(t) {
  if (t.hash) location.hash = t.hash;
  else location.href = t.href;
}

export function ChatRail({ activity, agent, session }) {
  const sessions = flattenSessions(activity);
  const current = `${agent}/${session}`;
  const back = `/${chatHash(agent, session)}`; // keeps this conversation's from
  const teams = useTeams();
  useEffect(() => {
    const t = setTimeout(() => touchMru(current), 2000);
    return () => clearTimeout(t);
  }, [current]);
  return (
    <SessionRail sessions={sessions} current={current}
      onPick={(s) => go(openTarget(s, "chat", location.hash))}
      onAgent={(a) => { location.href = isLocalAgent(a) ? "#/agents" : termLink(a, "", back); }}
      termHref={(s) => (s.pane && !isLocalAgent(s.agent) ? termLink(s.agent, s.pane, back) : "")}
      teams={teams.teams} onAddToTeam={teams.add} onLeaveTeam={teams.leave} teamError={teams.error} />
  );
}

export function AppSwitcher({ activity, page, chat }) {
  const keyTarget = useRef(null);
  useEffect(() => {
    const onKey = (e) => { if (keyTarget.current?.(e)) e.preventDefault(); };
    window.addEventListener("keydown", onKey);
    window.addEventListener("keyup", onKey);
    return () => { window.removeEventListener("keydown", onKey); window.removeEventListener("keyup", onKey); };
  }, []);
  const current = chat?.agent && chat?.id ? `${chat.agent}/${chat.id}` : "";
  return <Switcher sessions={flattenSessions(activity)} current={current}
    onPick={(s) => go(openTarget(s, page, location.hash))} keyTarget={keyTarget} />;
}
