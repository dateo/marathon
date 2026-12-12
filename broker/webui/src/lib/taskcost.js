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
        budget: info.budget || 0, budgetUsed: info.budgetUsed || 0, budgetState: info.budgetState || "",
        compare: info.compare || "", created: info.created || "", updated: info.updated || "", compactions: info.compactions || 0, sessions: 0, agents: new Set(), last: 0,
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
    comparisons: comparisons(tasks),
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

const FINISHED = ["done", "failed", "cancelled"];

// comparisons (#112): the tasks of each A/B comparison (phei team_spawn
// compare_tiers: the same task once per tier), side by side. A variant's
// duration runs from its task's creation to its end (or now, while open).
// best is the variant that got it done for the least, once every variant
// finished; null while one still runs or none was done.
export function comparisons(tasks, now = Date.now()) {
  const groups = new Map();
  for (const t of tasks) if (t.compare) groups.set(t.compare, [...(groups.get(t.compare) || []), t]);
  return [...groups.entries()].map(([id, list]) => {
    const variants = list.map((t) => {
      const start = t.created ? Date.parse(t.created) : NaN, end = FINISHED.includes(t.status) && t.updated ? Date.parse(t.updated) : now;
      return { id: t.id, label: (t.title.match(/\[([A-Z]): [a-z]+\]$/) || [])[1] || "", tier: t.tier, status: t.status,
        cost: t.t.cost, out: t.t.out, input: t.t.input, cacheShare: t.t.input ? t.t.cr / t.t.input : null,
        duration: Number.isFinite(start) ? Math.max(0, end - start) : null, retries: Math.max(0, (t.attempts || 0) - 1),
        compactions: t.compactions || 0, sessions: t.sessions };
    }).sort((a, b) => a.label.localeCompare(b.label) || TIERS.indexOf(a.tier) - TIERS.indexOf(b.tier));
    const title = list[0].title.replace(/\s*\[[A-Z]: [a-z]+\]$/, "");
    const finished = variants.every((v) => FINISHED.includes(v.status) || v.status === "unknown");
    const done = variants.filter((v) => v.status === "done").sort((a, b) => a.cost - b.cost);
    return { id, title, team: list[0].team, variants, finished, best: finished && done.length ? done[0].id : null,
      last: Math.max(...list.map((t) => t.last || 0)) };
  }).sort((a, b) => b.last - a.last);
}
