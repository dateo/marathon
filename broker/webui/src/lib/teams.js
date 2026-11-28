import { useCallback, useEffect, useState } from "react";
import { api } from "@/lib/api";

// phei's teams for the session rail: loaded through the broker every 15 s
// and after a change. Claude Code sessions are cc-<session id> in phei.
// Without phei (or away), teams stay empty and the rail offers nothing.
export function useTeams() {
  const [teams, setTeams] = useState([]);
  const [error, setError] = useState("");
  const load = useCallback(() => api("/api/phei/teams").then((v) => { setTeams(Array.isArray(v) ? v : []); setError(""); }).catch(() => setTeams([])), []);
  useEffect(() => {
    load();
    const t = setInterval(load, 15000);
    return () => clearInterval(t);
  }, [load]);
  const change = async (call) => {
    try { await call(); setError(""); } catch (e) { setError(e.message); }
    await load();
  };
  const add = (s, id) => change(() => api(`/api/phei/teams/${encodeURIComponent(id)}/members`, { session_id: `cc-${s.sessionId}` }));
  const leave = (s, id) => change(() => api(`/api/phei/teams/${encodeURIComponent(id)}/members/cc-${encodeURIComponent(s.sessionId)}`, undefined, "DELETE"));
  return { teams, error, add, leave };
}

// The task a team leader spawned member session sid (cc-…) for, or undefined.
export const spawnedTask = (view, sid) =>
  (view?.tasks || []).find((k) => k.spawnAgent && k.assignee === sid && k.status === "assigned");
