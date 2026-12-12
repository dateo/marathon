import { describe, it, expect } from "vitest";
const { toolSize } = await import("@/pages/MCP");

describe("MCP tool size (#111)", () => {
  it("takes the largest measurement of any agent, and none for unmeasured servers", () => {
    const agents = [
      { agent: "claude-1", servers: [{ name: "gitlab", tools: 40, toolBytes: 60000 }] },
      { agent: "claude-2", servers: [{ name: "gitlab", tools: 41, toolBytes: 61000 }, { name: "sonar" }] },
    ];
    expect(toolSize(agents, "gitlab")).toEqual({ tools: 41, bytes: 61000 });
    expect(toolSize(agents, "sonar")).toBe(null);
    expect(toolSize(agents, "nope")).toBe(null);
  });
});
