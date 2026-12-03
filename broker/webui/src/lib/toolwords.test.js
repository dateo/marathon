import { describe, it, expect } from "vitest";
import { toolFor, toolWords } from "@/lib/sessions";

describe("toolWords", () => {
  it("takes the relay's words, else reads the tool's name without the MCP prefix", () => {
    expect(toolWords({ name: "mcp__playwright__browser_click", detail: "Place order", title: "Clicked Place order" })).toBe("Clicked Place order");
    expect(toolWords({ name: "mcp__playwright__browser_click", detail: "Place order" })).toBe("click (playwright) · Place order");
    expect(toolWords({ name: "Bash", detail: "make test" })).toBe("Bash · make test");
    expect(toolWords(null)).toBe("");
  });
});

describe("toolFor", () => {
  it("says how long a step runs, from ten seconds on", () => {
    const at = "2026-12-03T10:00:00Z", t = Date.parse(at);
    expect(toolFor({ at }, t + 5000)).toBe("");
    expect(toolFor({ at }, t + 42000)).toBe("for 42 s");
    expect(toolFor({ at }, t + 5 * 60000)).toBe("for 5 min");
    expect(toolFor({ at }, t + 125 * 60000)).toBe("for 2 h 5 min");
    expect(toolFor({}, t)).toBe("");
  });
});
