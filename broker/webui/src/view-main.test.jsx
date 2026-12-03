import { describe, it, expect } from "vitest";
import { validTarget } from "./view-main";

describe("viewer parameters", () => {
  it("accepts the agents the stack creates and absolute paths", () => {
    expect(validTarget("claude-1", "/tmp/a")).toBe(true);
    expect(validTarget("claude-local-2", "/tmp/a")).toBe(true);
  });
  it("rejects other agents and relative paths", () => {
    expect(validTarget("x", "/tmp/a")).toBe(false);
    expect(validTarget("claude-1", "tmp/a")).toBe(false);
    expect(validTarget("claude-local-", "/a")).toBe(false);
  });
});
