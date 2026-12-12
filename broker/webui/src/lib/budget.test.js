import { describe, it, expect } from "vitest";
import { budgetWords } from "@/lib/budget";

describe("budgetWords", () => {
  it("says how much of a budget a task used, or that it stopped", () => {
    expect(budgetWords({})).toBe("");
    expect(budgetWords({ budget: 10000, budgetUsed: 8300, budgetState: "warned" })).toMatch(/^budget 8\.3k of 10k \(83 %\)$/);
    expect(budgetWords({ budget: 10000, budgetUsed: 12000, budgetState: "stopped" })).toBe("stopped at its budget of 10k");
  });
});
