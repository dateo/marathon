import { describe, it, expect } from "vitest";
const { stateOf } = await import("@/pages/Sessions");

describe("Sessions stateOf", () => {
  it("a question on screen needs you, even with background shells running", () => {
    expect(stateOf({ live: { status: "waiting" } }, { status: "waiting", shells: 2 }).word).toBe("Needs you");
    expect(stateOf({ live: { status: "idle" } }, { status: "idle", shells: 2 }).word).toBe("Background");
  });
});
