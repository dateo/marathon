// A team's playbook roles on its board (phei: agent-teams.md, "Playbooks").

const BUSY = ["approval", "spawning", "assigned"];

// roleSeats: each role of the team's playbook with its seats and how many of
// them unfinished spawned tasks hold.
export function roleSeats(team, tasks) {
  return (team.playbook?.spec?.roles || []).map((r) => ({
    ...r,
    seats: r.seats > 0 ? r.seats : (r.agents || []).length,
    used: (tasks || []).filter((k) => k.role === r.name && k.spawnAgent && BUSY.includes(k.status)).length,
  }));
}

// escalations: the tasks k tries again, oldest first, as far as the board still has them.
export function escalations(k, tasks) {
  const byId = new Map((tasks || []).map((t) => [t.id, t]));
  const out = [];
  for (let cur = byId.get(k.escalatedFrom); cur && out.length < 10; cur = byId.get(cur.escalatedFrom)) out.unshift(cur);
  return out;
}

export const tierWord = (t) => (t === "by_rule" ? "by the rules" : t || "agent's default");

export const REVIEW = {
  pending: { tone: "info", word: "in review" },
  passed: { tone: "success", word: "review passed" },
  rejected: { tone: "danger", word: "review rejected" },
  not_reviewed: { tone: "warning", word: "not reviewed" },
};
