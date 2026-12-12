// Cost per team task: the usage page's sessions (already summed for the range,
// each with s.t) grouped by the phei task they worked on, and the figures that
// say whether the spend bought results: what a done task costs on average,
// what failed tasks cost, and the share of finished tasks that were done.

// phei's task states (open, waiting for approval, spawning, assigned, done,
// failed, cancelled); "unknown" is a task phei no longer has.
export const TASK_STATUS = {
  open: { word: "Open", tone: "neutral" },
  approval: { word: "Needs approval", tone: "warning" },
  spawning: { word: "Starting", tone: "info" },
  assigned: { word: "Working", tone: "info" },
  done: { word: "Done", tone: "success" },
  failed: { word: "Failed", tone: "danger" },
  cancelled: { word: "Cancelled", tone: "neutral" },
  unknown: { word: "Unknown", tone: "neutral" },
};
export const taskStatus = (s) => TASK_STATUS[s] || TASK_STATUS.unknown;

export const TIERS = ["small", "default", "large"];

export function taskCosts(sessions, infos = {}) {
  const byTask = new Map();
  for (const s of sessions) {
    if (!s.task) continue;
    let t = byTask.get(s.task);
    if (!t) {
      const info = infos[s.task] || { status: "unknown" };
      t = { id: s.task, title: info.title || "", team: info.team || "", status: info.status || "unknown",
        attempts: info.attempts || 0, tier: info.tier || "default", escalatedFrom: info.escalatedFrom || "",
        budget: info.budget || 0, budgetUsed: info.budgetUsed || 0, budgetState: info.budgetState || "", sessions: 0, agents: new Set(), last: 0,
        t: { cost: 0, out: 0, input: 0, cr: 0, n: 0 } };
      byTask.set(s.task, t);
    }
    t.sessions += 1;
    t.agents.add(s.agent);
    t.last = Math.max(t.last, s.last || 0);
    for (const k of Object.keys(t.t)) t.t[k] += s.t[k] || 0;
  }
  const tasks = [...byTask.values()].map((t) => ({ ...t, agents: [...t.agents].sort() }));
  const done = tasks.filter((t) => t.status === "done");
  const failed = tasks.filter((t) => t.status === "failed");
  const sum = (list) => list.reduce((s, t) => s + t.t.cost, 0);
  const finished = done.length + failed.length;
  // Per model tier (#109): how many tasks ran on it, how many finished ones were
  // done, and what a done task cost there.
  const byTier = TIERS.map((tier) => {
    const on = tasks.filter((t) => t.tier === tier);
    const d = on.filter((t) => t.status === "done"), f = on.filter((t) => t.status === "failed");
    return { tier, tasks: on.length, done: d.length, failed: f.length,
      perDone: d.length ? sum(d) / d.length : null, doneRate: d.length + f.length ? d.length / (d.length + f.length) : null };
  }).filter((r) => r.tasks > 0);
  const escalated = tasks.filter((t) => t.escalatedFrom).length;
  return {
    tasks,
    byTier,
    escalated,
    // Of the tasks in the range, the share that tried a failed one again a tier up.
    escalationRate: tasks.length ? escalated / tasks.length : null,
    done: done.length,
    failed: failed.length,
    open: tasks.filter((t) => !["done", "failed", "cancelled", "unknown"].includes(t.status)).length,
    perDone: done.length ? sum(done) / done.length : null,
    failedCost: sum(failed),
    // Done and failed tasks together: what one done task costs including the failures.
    perDoneAll: done.length ? (sum(done) + sum(failed)) / done.length : null,
    doneRate: finished ? done.length / finished : null,
    total: sum(tasks),
  };
}
