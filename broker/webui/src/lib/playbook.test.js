import { describe, it, expect } from "vitest";
import { cleanSpec, newSpec, roleLine, toYaml } from "@/lib/playbook";

describe("playbook", () => {
  it("sends phei a clean spec", () => {
    const spec = {
      flow: { pstack: true, goal: false },
      spawn: { mode: "free", max: "4" },
      roles: [{ name: " lead ", agents: ["claude-2"], tier: "", seats: "0" },
        { name: "local", agents: ["claude-local-1"], for: "private-data, , offline", seats: "1" },
        { name: "reviewer", agents: ["claude-5"], tier: "large", review: true }],
      rules: [{ when: { kind: "change", risk: "", filesLt: "4" }, tier: "small" }, { otherwise: true, when: { kind: "x" }, tier: "default" }],
      escalate: { afterFailures: "2", path: ["large", "small"] },
    };
    expect(cleanSpec(spec)).toEqual({
      flow: { pstack: true },
      spawn: { mode: "free", max: 4 },
      roles: [{ name: "lead", agents: ["claude-2"] },
        { name: "local", agents: ["claude-local-1"], seats: 1, for: ["private-data", "offline"] },
        { name: "reviewer", agents: ["claude-5"], tier: "large", review: true }],
      rules: [{ when: { kind: "change", filesLt: 4 }, tier: "small" }, { otherwise: true, tier: "default" }],
      escalate: { afterFailures: 2, path: ["small", "large"] },
    });
  });

  it("leaves out escalation at 0 and an unset spawn", () => {
    const s = cleanSpec({ ...newSpec(), escalate: { afterFailures: 0, path: ["small"] } });
    expect(s.escalate).toBeUndefined();
    expect(s.spawn).toBeUndefined();
    expect(s.flow).toBeUndefined();
  });

  it("shows YAML for reading", () => {
    const y = toYaml("feature", { ...newSpec(), flow: { goal: true } });
    expect(y).toContain("name: feature");
    expect(y).toContain("flow: { goal: true }");
    expect(y).toContain("  builder: { agents: [], tier: by_rule }");
    expect(y).toContain("  - { when: { kind: docs }, tier: small }");
    expect(y).toContain("  - { otherwise: true, tier: default }");
    expect(y).toContain("escalate: { afterFailures: 2, path: [small, default, large] }");
  });

  it("sums a role up", () => {
    expect(roleLine({ name: "builder", agents: ["claude-3", "claude-4"], tier: "by_rule" })).toBe("builder: claude-3, claude-4 · by rule");
    expect(roleLine({ name: "reviewer", agents: ["claude-5"], tier: "large", review: true })).toBe("reviewer: claude-5 · large · reviews");
  });
});
