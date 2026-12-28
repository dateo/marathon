import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, waitFor, fireEvent } from "@testing-library/react";

const calls = [];
let answer = {};
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path) => { calls.push(path); return answer; }),
}));
const { TeamScorecard, duration } = await import("@/components/teamscore");

afterEach(() => { cleanup(); calls.length = 0; });

const score = {
  history: true, done: 4, failed: 1, cancelled: 0, doneCost: 6, failedCost: 1, leaderCost: 3,
  perDone: 2.5, leaderShare: 0.3, doneRate: 0.8, leadTime: 5400, workTime: 2700, questionWait: 200,
  holds: { answered: 3, timeout: 1 }, rework: 1, checks: { pass: 2, fail: 1, not_runnable: 1 }, byRole: [{ role: "builder", tasks: 4, done: 3, failed: 1, perDone: 1.4 }], byTier: [{ tier: "small", tasks: 3, done: 3, failed: 0, perDone: 1.2 }, { tier: "default", tasks: 2, done: 1, failed: 1, perDone: null }],
};

describe("TeamScorecard", () => {
  it("shows cost per done task with the leader, timings, holds and rework", async () => {
    answer = { score, previous: { ...score, perDone: 2, questionWait: 400 } };
    render(<TeamScorecard team="t_1" />);
    await screen.findByText("Cost per done task, leader included");
    expect(calls[0]).toBe("/api/teams/t_1/score?days=7");
    expect(screen.getByText("$2.50")).toBeTruthy();
    expect(screen.getByText("80%")).toBeTruthy();
    expect(screen.getByText("1.5 h")).toBeTruthy();
    expect(screen.getByText("working 45 min")).toBeTruthy();
    expect(screen.getByText("answered by the leader")).toBeTruthy();
    expect(screen.getByText("1 of 4 redone within 7 days.")).toBeTruthy();
    expect(screen.getByText("1 of 3 checks run again failed, 1 named no command")).toBeTruthy();
    expect(screen.getByText("By role")).toBeTruthy();
    expect(screen.getByText("builder")).toBeTruthy();
    expect(screen.getByRole("img").getAttribute("aria-label")).toContain("Leader 30%");
  });

  it("asks for 30 days, and says so when phei keeps no history", async () => {
    answer = { score: { ...score, history: false }, previous: score };
    render(<TeamScorecard team="t_1" />);
    await screen.findByText(/update phei/);
    fireEvent.click(screen.getByRole("radio", { name: "30 days" }));
    await waitFor(() => expect(calls.at(-1)).toBe("/api/teams/t_1/score?days=30"));
  });

  it("says when nothing finished", async () => {
    answer = { score: { ...score, done: 0, failed: 0, cancelled: 0, holds: {} }, previous: score };
    render(<TeamScorecard team="t_1" />);
    await screen.findByText("No finished tasks or held questions in the last 7 days.");
  });
});

describe("duration", () => {
  it("picks a unit people read at a glance", () => {
    expect([duration(null), duration(45), duration(600), duration(5400), duration(3 * 86400)]).toEqual(["–", "45 s", "10 min", "1.5 h", "3.0 d"]);
  });
});
