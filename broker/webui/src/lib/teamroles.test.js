import { describe, it, expect } from "vitest";
import { escalations, roleSeats } from "@/lib/teamroles";

describe("teamroles", () => {
  const team = { playbook: { spec: { roles: [{ name: "builder", agents: ["a", "b"] }, { name: "local", agents: ["c"], seats: 2 }] } } };
  it("counts the seats unfinished spawns hold", () => {
    const tasks = [
      { role: "builder", spawnAgent: "a", status: "assigned" }, { role: "builder", spawnAgent: "b", status: "approval" },
      { role: "builder", spawnAgent: "a", status: "done" }, { role: "builder", status: "assigned" },
    ];
    expect(roleSeats(team, tasks).map((r) => [r.name, r.used, r.seats])).toEqual([["builder", 2, 2], ["local", 0, 2]]);
    expect(roleSeats({}, tasks)).toEqual([]);
  });
  it("follows a task's attempts back", () => {
    const tasks = [{ id: "k1" }, { id: "k2", escalatedFrom: "k1" }, { id: "k3", escalatedFrom: "k2" }];
    expect(escalations(tasks[2], tasks).map((t) => t.id)).toEqual(["k1", "k2"]);
    expect(escalations({ escalatedFrom: "gone" }, tasks)).toEqual([]);
  });
});
