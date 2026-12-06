import { describe, it, expect } from "vitest";
import { scrollPlan } from "@/pages/Chat";

describe("scrollPlan", () => {
  const base = { opening: false, ask: null, askSeen: null, atEnd: false, fresh: false };

  it("opens at a waiting request, else at your last message", () => {
    expect(scrollPlan({ ...base, opening: true, ask: "q1" })).toBe("ask");
    expect(scrollPlan({ ...base, opening: true })).toBe("anchor");
  });

  it("goes to a request that loads just after opening, or while at the end", () => {
    expect(scrollPlan({ ...base, ask: "q1", fresh: true })).toBe("ask");
    expect(scrollPlan({ ...base, ask: "q2", askSeen: "q1", atEnd: true })).toBe("ask");
  });

  it("leaves you where you read, and goes to a request only once", () => {
    expect(scrollPlan({ ...base, ask: "q1" })).toBeNull(); // scrolled up in the history
    expect(scrollPlan({ ...base, ask: "q1", askSeen: "q1", atEnd: true })).toBe("end");
    expect(scrollPlan({ ...base, ask: "q1", askSeen: "q1", fresh: true })).toBeNull();
  });
});
