import { describe, it, expect } from "vitest";
import { sessionState, sessionStateKey } from "@/lib/sessionstate";

describe("sessionState", () => {
  it("names every state", () => {
    expect(sessionStateKey({ waiting: "permission", status: "busy" })).toBe("needs-you");
    expect(sessionStateKey({ waiting: "dialog" })).toBe("needs-you");
    expect(sessionStateKey({ status: "waiting", shells: 2 })).toBe("needs-you");
    expect(sessionStateKey({ waiting: "interrupted" }, { live: false })).toBe("interrupted");
    expect(sessionStateKey({ waiting: "idle", waitingOpen: 2, status: "idle" })).toBe("open-points");
    expect(sessionStateKey({ status: "busy", shells: 1 })).toBe("working");
    expect(sessionStateKey({ status: "idle", shells: 1 })).toBe("background");
    expect(sessionStateKey({ status: "idle" }, { pending: true })).toBe("new");
    expect(sessionStateKey({ waiting: "idle", status: "idle" })).toBe("idle");
    expect(sessionStateKey(null)).toBe("ended");
  });

  it("counts open points", () => {
    expect(sessionState({ waiting: "idle", waitingOpen: 1 }).word).toBe("1 open point");
    expect(sessionState({ waiting: "idle", waitingOpen: 3 }).word).toBe("3 open points");
  });
});
