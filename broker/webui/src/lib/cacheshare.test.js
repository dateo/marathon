import { describe, it, expect } from "vitest";
import { cacheShare, lowCache } from "@/lib/cacheshare";

describe("cache share", () => {
  const byAgent = { "claude-1": { input: 10_000_000, cr: 9_000_000 } };
  it("is the share of input read from the cache", () => {
    expect(cacheShare({ input: 0, cr: 0 })).toBe(null);
    expect(cacheShare(byAgent["claude-1"])).toBe(0.9);
  });
  it("flags sessions far below their agent's usual share, with enough input to tell", () => {
    expect(lowCache({ agent: "claude-1", t: { input: 1_000_000, cr: 500_000 } }, byAgent)).toBe(true);
    expect(lowCache({ agent: "claude-1", t: { input: 1_000_000, cr: 800_000 } }, byAgent)).toBe(false);
    expect(lowCache({ agent: "claude-1", t: { input: 50_000, cr: 0 } }, byAgent)).toBe(false);
    expect(lowCache({ agent: "claude-9", t: { input: 1_000_000, cr: 0 } }, byAgent)).toBe(false);
  });
});
