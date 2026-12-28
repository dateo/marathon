import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, waitFor, fireEvent, within } from "@testing-library/react";

const calls = [];
let answers = {};
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path, body, method) => {
    calls.push({ path, body, method: method || (body !== undefined ? "POST" : "GET") });
    const a = answers[`${method || (body !== undefined ? "POST" : "GET")} ${path}`];
    if (a instanceof Error) throw a;
    return a;
  }),
}));
vi.mock("@/components/common", async (orig) => ({ ...(await orig()), toast: vi.fn() }));
const { PlaybooksPanel } = await import("@/components/playbooks");

afterEach(() => { cleanup(); calls.length = 0; answers = {}; });

const feature = {
  id: "pb_0123456789abcdef", name: "feature", version: 3,
  spec: {
    roles: [{ name: "lead", agents: ["claude-2"] }, { name: "builder", agents: ["claude-3"], tier: "by_rule", seats: 2 }],
    rules: [{ when: { kind: "docs" }, tier: "small" }, { otherwise: true, tier: "default" }],
    escalate: { afterFailures: 2, path: ["small", "default", "large"] },
  },
  history: [{ version: 2, name: "feature", saved: "2026-12-28T08:00:00Z", spec: { roles: [{ name: "lead", agents: ["claude-9"] }] } }],
};

const open = async () => {
  answers["GET /api/phei/teams/playbooks"] = [feature];
  answers["GET /api/phei/teams/playbooks/pb_0123456789abcdef"] = feature;
  const onTeamsChanged = vi.fn();
  render(<PlaybooksPanel admin agents={["claude-2", "claude-3", "claude-4"]} onClose={() => {}} onTeamsChanged={onTeamsChanged} onSignedOut={() => {}} />);
  fireEvent.click(await screen.findByText("builder: claude-3 · by rule"));
  await screen.findByText(/Version 3\./);
  return onTeamsChanged;
};

describe("PlaybooksPanel", () => {
  it("edits a role and a rule and saves over the version it read", async () => {
    await open();
    const builder = document.querySelector("[data-role='builder']");
    fireEvent.click(within(builder).getByLabelText("claude-4"));
    fireEvent.change(within(builder).getByLabelText("Seats"), { target: { value: "3" } });
    const rule1 = document.querySelector("[data-rule='1']");
    fireEvent.change(within(rule1).getByLabelText("Then the tier"), { target: { value: "default" } });
    fireEvent.click(screen.getByRole("button", { name: "Move rule 2 up" }));
    expect(document.querySelector("[data-yaml]").textContent).toContain("builder: { agents: [claude-3, claude-4], tier: by_rule, seats: 3 }");
    answers["PUT /api/phei/teams/playbooks/pb_0123456789abcdef"] = { ...feature, version: 4 };
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls.some((c) => c.method === "PUT")).toBe(true));
    const put = calls.find((c) => c.method === "PUT");
    expect(put.body.version).toBe(3);
    expect(put.body.spec.roles[1]).toEqual({ name: "builder", agents: ["claude-3", "claude-4"], tier: "by_rule", seats: 3 });
    expect(put.body.spec.rules).toEqual([{ otherwise: true, tier: "default" }, { when: { kind: "docs" }, tier: "default" }]);
  });

  it("restores an earlier version into the form", async () => {
    await open();
    fireEvent.click(screen.getByText("Earlier versions (1)"));
    fireEvent.click(screen.getByRole("button", { name: "Restore" }));
    expect(document.querySelector("[data-yaml]").textContent).toContain("lead: { agents: [claude-9] }");
    expect(document.querySelector("[data-role='builder']")).toBeNull();
  });

  it("shows phei's refusal of a stale save", async () => {
    await open();
    answers["PUT /api/phei/teams/playbooks/pb_0123456789abcdef"] = new Error("playbook feature is at version 4, not 3; load it again");
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/at version 4, not 3/)).toBeTruthy();
  });

  it("starts a team from the playbook", async () => {
    const onTeamsChanged = await open();
    fireEvent.change(screen.getByLabelText("Team name"), { target: { value: "shop" } });
    answers["POST /api/phei/teams"] = { id: "t_0000000000000001" };
    fireEvent.click(screen.getByRole("button", { name: "Start team" }));
    await waitFor(() => expect(onTeamsChanged).toHaveBeenCalled());
    expect(calls.find((c) => c.path === "/api/phei/teams").body).toEqual({ name: "shop", playbook: "pb_0123456789abcdef" });
  });

  it("creates a new playbook", async () => {
    answers["GET /api/phei/teams/playbooks"] = [];
    render(<PlaybooksPanel admin agents={["claude-2"]} onClose={() => {}} onTeamsChanged={() => {}} onSignedOut={() => {}} />);
    fireEvent.click(await screen.findByRole("button", { name: "New playbook" }));
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "sweep" } });
    answers["POST /api/phei/teams/playbooks"] = { ...feature, id: "pb_00000000000000ff", name: "sweep", version: 1, history: [] };
    fireEvent.click(screen.getByRole("button", { name: "Create playbook" }));
    await waitFor(() => expect(calls.some((c) => c.path === "/api/phei/teams/playbooks" && c.method === "POST")).toBe(true));
    const post = calls.find((c) => c.method === "POST");
    expect(post.body.name).toBe("sweep");
    expect(post.body.version).toBe(0);
    expect(post.body.spec.roles.map((r) => r.name)).toEqual(["lead", "builder"]);
  });

  it("is read only for others", async () => {
    answers["GET /api/phei/teams/playbooks"] = [feature];
    render(<PlaybooksPanel agents={[]} onClose={() => {}} onTeamsChanged={() => {}} onSignedOut={() => {}} />);
    await screen.findByText("builder: claude-3 · by rule");
    expect(screen.queryByRole("button", { name: "New playbook" })).toBeNull();
  });
});
