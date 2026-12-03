import { describe, it, expect } from "vitest";
import { groupRows, managedElsewhere } from "@/lib/envgroups";

describe("envgroups", () => {
  const rows = [
    { key: "AGENT_COUNT", value: "2" }, { key: "AGENT_3_LABEL", value: "" }, { key: "AGENT_1_LABEL", value: "x" },
    { key: "BROKER_TOKEN" }, { key: "GITLAB_TOKEN", problem: "missing" }, { key: "SOMETHING_ELSE" },
  ];
  it("puts each key into the first group that takes it", () => {
    const g = Object.fromEntries(groupRows(rows).map((x) => [x.id, x.rows.map((r) => r.key)]));
    expect(g.agents).toEqual(["AGENT_COUNT", "AGENT_3_LABEL", "AGENT_1_LABEL"]);
    expect(g.access).toEqual(["BROKER_TOKEN"]);
    expect(g.other).toEqual(["SOMETHING_ELSE"]);
    expect(groupRows(rows).find((x) => x.id === "mcp").problems).toBe(1);
  });
  it("names the keys set elsewhere", () => {
    expect(managedElsewhere("AGENT_COUNT", rows)).toMatch(/Containers/);
    expect(managedElsewhere("AGENT_3_LABEL", rows)).toMatch(/claude-3/);
    expect(managedElsewhere("AGENT_1_LABEL", rows)).toBe("");
    expect(managedElsewhere("LLM_TOKEN_LOCAL_1", rows)).toMatch(/stack/);
  });
});
