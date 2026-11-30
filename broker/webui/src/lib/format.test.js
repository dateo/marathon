import { describe, it, expect } from "vitest";
import { agentNumber } from "@/lib/format";

// Agent colours: claude-N is chart-N; the local-model agents follow the five as
// chart-6 … chart-8, so claude-local-1 never looks like claude-1.
describe("agentNumber", () => {
  it("gives claude-N chart-N", () => {
    expect([1, 2, 3, 4, 5].map((n) => agentNumber(`claude-${n}`))).toEqual([1, 2, 3, 4, 5]);
  });
  it("gives the local-model agents their own colours after the five", () => {
    expect(["claude-local-1", "claude-local-2", "claude-local-3", "claude-local-4"].map(agentNumber)).toEqual([6, 7, 8, 6]);
    expect(agentNumber("claude-local-1")).not.toBe(agentNumber("claude-1"));
  });
  it("puts a name without a number last", () => {
    expect(agentNumber("claude")).toBe(8);
  });
});
