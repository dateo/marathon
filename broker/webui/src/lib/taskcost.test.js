import { describe, expect, it } from "vitest";
import { taskCosts, taskStatus } from "./taskcost";

const s = (agent, id, task, cost, extra = {}) => ({ agent, id, task, last: 100, t: { cost, out: 10, input: 100, cr: 50, n: 1 }, ...extra });

describe("taskCosts", () => {
  it("sums a task's sessions and prices done and failed tasks", () => {
    const v = taskCosts([
      s("claude-1", "a", "k_a", 2), s("claude-2", "b", "k_a", 4, { last: 300 }),
      s("claude-1", "c", "k_b", 3), s("claude-1", "d", "k_c", 1), s("claude-1", "e", undefined, 99),
    ], {
      k_a: { title: "Fix login", team: "shop", status: "done", attempts: 2 },
      k_b: { title: "Port API", team: "shop", status: "failed" },
      k_c: { title: "Docs", team: "shop", status: "assigned" },
    });
    const a = v.tasks.find((t) => t.id === "k_a");
    expect(a).toMatchObject({ title: "Fix login", sessions: 2, agents: ["claude-1", "claude-2"], last: 300, attempts: 2 });
    expect(a.t).toEqual({ cost: 6, out: 20, input: 200, cr: 100, n: 2 });
    expect(v).toMatchObject({ done: 1, failed: 1, open: 1, perDone: 6, failedCost: 3, perDoneAll: 9, doneRate: 0.5, total: 10 });
  });

  it("has no per-task figures without finished tasks, and marks tasks phei does not know", () => {
    const v = taskCosts([s("claude-1", "a", "k_x", 2)], {});
    expect(v).toMatchObject({ done: 0, failed: 0, open: 0, perDone: null, perDoneAll: null, doneRate: null });
    expect(v.tasks[0].status).toBe("unknown");
  });

  it("splits by model tier and counts escalations", () => {
    const v = taskCosts([s("c", "a", "k_a", 1), s("c", "b", "k_b", 4), s("c", "c", "k_c", 2), s("c", "d", "k_d", 9)], {
      k_a: { status: "failed", tier: "small" },
      k_b: { status: "done", tier: "default", escalatedFrom: "k_a" },
      k_c: { status: "done", tier: "small" },
      k_d: { status: "done" },
    });
    expect(v.byTier).toEqual([
      { tier: "small", tasks: 2, done: 1, failed: 1, perDone: 2, doneRate: 0.5 },
      { tier: "default", tasks: 2, done: 2, failed: 0, perDone: 6.5, doneRate: 1 },
    ]);
    expect(v).toMatchObject({ escalated: 1, escalationRate: 0.25 });
  });

  it("words statuses", () => {
    expect(taskStatus("done")).toEqual({ word: "Done", tone: "success" });
    expect(taskStatus("assigned")).toEqual({ word: "Working", tone: "info" });
    expect(taskStatus("something-new").word).toBe("Unknown");
  });
});
