import { describe, it, expect, afterEach, vi } from "vitest";
import { currentStep, flattenSessions, readMru, touchMru, orderByMru } from "@/lib/sessions";

afterEach(() => { vi.restoreAllMocks(); localStorage.clear(); });

const activity = { agents: [
  { agent: "claude-2", sessions: [
    { sessionId: "b2", pane: "%4", title: "", prompt: "Fix the login", status: "busy", since: 200 },
    { sessionId: "", pane: "%9", title: "no id" },
  ] },
  { agent: "claude-1", sessions: [
    { sessionId: "a2", pane: "", title: "", prompt: "", status: "idle", since: 300 },
    { sessionId: "a1", pane: "%1", title: "Spec freeze", status: "idle", since: 100, waiting: "idle" },
  ] },
] };

describe("currentStep", () => {
  it("shows the step only while the session works, waits on shells or waits for you", () => {
    expect(currentStep({ status: "busy", step: "Running tests" })).toBe("Running tests");
    expect(currentStep({ status: "waiting", step: "Running tests" })).toBe("Running tests");
    expect(currentStep({ status: "idle", shells: 1, step: "Running tests" })).toBe("Running tests");
    expect(currentStep({ status: "idle", step: "Running tests" })).toBe(""); // the turn is over
    expect(currentStep(undefined)).toBe("");
  });
});

describe("flattenSessions", () => {
  it("orders by age: agent by agent, the oldest session first, however recently each was active", () => {
    const act = { agents: [
      { agent: "claude-10", sessions: [{ sessionId: "z", started: 5, since: 999 }] },
      { agent: "claude-2", sessions: [
        { sessionId: "new", started: 300, since: 1 },
        { sessionId: "old", started: 100, since: 900 },
        { sessionId: "tie-b", started: 200, since: 5 },
        { sessionId: "tie-a", started: 200, since: 6 },
      ] },
    ] };
    expect(flattenSessions(act).map((s) => s.key)).toEqual(["claude-2/old", "claude-2/tie-a", "claude-2/tie-b", "claude-2/new", "claude-10/z"]);
  });
  it("a question on screen waits, even with background shells running", () => {
    const [s] = flattenSessions({ agents: [{ agent: "claude-1", sessions: [
      { sessionId: "q1", status: "waiting", waitingFor: "input needed", shells: 2, step: "Running tests", since: 1 }] }] });
    expect(s.waiting).toBe("terminal");
    expect(s.status).toBe("waiting");
    expect(s.step).toBe("Running tests");
  });
  it("flattens agents in order and skips id-less entries", () => {
    expect(flattenSessions(activity).map((s) => s.key)).toEqual(["claude-1/a1", "claude-1/a2", "claude-2/b2"]);
  });
  it("title falls back to prompt then untitled", () => {
    const by = Object.fromEntries(flattenSessions(activity).map((s) => [s.key, s]));
    expect(by["claude-1/a1"].title).toBe("Spec freeze");
    expect(by["claude-2/b2"].title).toBe("Fix the login");
    expect(by["claude-1/a2"].title).toBe("untitled");
    expect(by["claude-1/a1"].waiting).toBe(""); // finished, nothing open: idle, not waiting
    expect(by["claude-1/a2"].pane).toBe("");
  });
  it("a finished turn with background shells still running works, it does not wait", () => {
    const [s] = flattenSessions({ agents: [{ agent: "claude-1", sessions: [
      { sessionId: "c1", status: "idle", shells: 1, waiting: "idle" }] }] });
    expect(s.waiting).toBe("");
    expect(s.status).toBe("busy");
  });
  it("a real question waits even while background shells run", () => {
    const [s] = flattenSessions({ agents: [{ agent: "claude-1", sessions: [
      { sessionId: "c1", status: "idle", shells: 1, waiting: "permission" }] }] });
    expect(s.waiting).toBe("permission");
  });
  it("a finished turn with open points waits", () => {
    const [s] = flattenSessions({ agents: [{ agent: "claude-1", sessions: [
      { sessionId: "c1", status: "idle", waiting: "idle", waitingOpen: 2 }] }] });
    expect(s.waiting).toBe("idle");
  });
  it("copes with no activity", () => {
    expect(flattenSessions(null)).toEqual([]);
  });
});

describe("MRU", () => {
  it("touchMru moves to front, dedupes, caps at 30", () => {
    for (let i = 0; i < 31; i++) touchMru(`claude-1/s${i}`);
    touchMru("claude-1/s5");
    const mru = readMru();
    expect(mru).toHaveLength(30);
    expect(mru[0]).toBe("claude-1/s5");
    expect(mru.filter((k) => k === "claude-1/s5")).toHaveLength(1);
    expect(mru).not.toContain("claude-1/s0");
  });
  it("orderByMru puts used first", () => {
    const sessions = flattenSessions(activity);
    expect(orderByMru(sessions, ["claude-2/b2", "claude-1/gone"]).map((s) => s.key))
      .toEqual(["claude-2/b2", "claude-1/a1", "claude-1/a2"]);
  });
  it("storage that throws gives an empty MRU and touch does not throw", () => {
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => { throw new Error("blocked"); });
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("blocked"); });
    expect(readMru()).toEqual([]);
    expect(() => touchMru("claude-1/a1")).not.toThrow();
  });
});
