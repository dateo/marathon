import { useCallback, useEffect, useState } from "react";
import { api } from "@/lib/api";

// phei's teams for the session rail: loaded through the broker every 15 s
// and after a change. Claude Code sessions are cc-<session id> in phei.
// Without phei (or away), teams stay empty and the rail offers nothing.
// Only an admin changes teams (broker/main.go): add and leave are undefined
// for everyone else, so the rail offers no team controls.
export function useTeams() {
  const [teams, setTeams] = useState([]);
  const [error, setError] = useState("");
  const [admin, setAdmin] = useState(false);
  useEffect(() => { api("/api/me").then((me) => setAdmin(!!me?.admin)).catch(() => setAdmin(false)); }, []);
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
  return admin ? { teams, error, add, leave } : { teams, error };
}

// The task a team leader spawned member session sid (cc-…) for, or undefined.
export const spawnedTask = (view, sid) =>
  (view?.tasks || []).find((k) => k.spawnAgent && k.assignee === sid && k.status === "assigned");
