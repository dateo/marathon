import { describe, it, expect } from "vitest";
import { render, screen, within } from "@testing-library/react";
import { taskCosts, comparisons } from "@/lib/taskcost";
import { Comparisons, duration } from "@/components/comparisons";

const t = (cost, input, cr, out = 1000) => ({ cost, out, input, cr, n: 3 });
const sessions = [
  { agent: "claude-2", task: "k_a", last: 100, t: t(1.2, 1_000_000, 900_000) },
  { agent: "claude-2", task: "k_b", last: 90, t: t(3.4, 800_000, 600_000) },
  { agent: "claude-2", task: "k_b", last: 95, t: t(0.6, 200_000, 100_000) },
  { agent: "claude-1", task: "k_x", last: 80, t: t(9, 1, 0) },
];
const infos = {
  k_a: { title: "Fix the tests [A: small]", team: "shop", status: "failed", tier: "small", compare: "c_1",
    created: "2026-12-12T10:00:00Z", updated: "2026-12-12T10:20:00Z", attempts: 1, compactions: 3 },
  k_b: { title: "Fix the tests [B: default]", team: "shop", status: "done", tier: "default", compare: "c_1",
    created: "2026-12-12T10:00:00Z", updated: "2026-12-12T11:05:00Z", attempts: 2 },
  k_x: { title: "Something else", status: "done" },
};

describe("A/B comparisons (#112)", () => {
  it("groups a comparison's tasks with cost and outcome per variant", () => {
    const [c, ...rest] = taskCosts(sessions, infos).comparisons;
    expect(rest).toEqual([]);
    expect(c.title).toBe("Fix the tests");
    expect(c.variants.map((v) => [v.label, v.tier, v.status])).toEqual([["A", "small", "failed"], ["B", "default", "done"]]);
    const [a, b] = c.variants;
    expect(a.cost).toBe(1.2);
    expect(b.cost).toBeCloseTo(4);
    expect(b.cacheShare).toBe(0.7);
    expect([a.duration, b.duration]).toEqual([20 * 60000, 65 * 60000]);
    expect([a.retries, b.retries, a.compactions]).toEqual([0, 1, 3]);
    expect([c.finished, c.best]).toEqual([true, "k_b"]);
  });

  it("names no best variant while one still runs", () => {
    const now = Date.parse("2026-12-12T10:30:00Z");
    const tasks = taskCosts(sessions, { ...infos, k_b: { ...infos.k_b, status: "assigned" } }).tasks;
    const [c] = comparisons(tasks, now);
    expect([c.finished, c.best, c.variants[1].duration]).toEqual([false, null, 30 * 60000]);
  });

  it("shows each variant's figures side by side", () => {
    render(<Comparisons list={taskCosts(sessions, infos).comparisons} during="in the last 7 days" />);
    const card = screen.getByRole("region", { name: "Comparison: Fix the tests" });
    expect(within(card).getByText("A: small")).toBeTruthy();
    expect(within(card).getByText("done for the least")).toBeTruthy();
    expect(within(card).getByText("Failed")).toBeTruthy();
    expect(within(card).getByText("1 h 05 min")).toBeTruthy();
    expect(within(card).getByText("70%")).toBeTruthy();
  });

  it("formats durations", () => {
    expect([duration(null), duration(5 * 60000), duration(125 * 60000)]).toEqual(["—", "5 min", "2 h 05 min"]);
  });
});
