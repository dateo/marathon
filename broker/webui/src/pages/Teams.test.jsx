import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, fireEvent, cleanup, waitFor, within } from "@testing-library/react";

// Teams: standing teams (by agent) the user makes, edits and deletes through
// phei; teams agents formed themselves are shown read-only.

const calls = [];
let teams;
let fail = null;
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path, body, method) => {
    calls.push({ path, body, method: method || (body === undefined ? "GET" : "POST") });
    if (fail) throw new Error(fail);
    if (path === "/api/phei/teams" && body === undefined && !method) return teams;
    if (method === "PATCH" && body?.name === "taken") throw new Error("invalid answer: you already have a team called taken");
    return {};
  }),
}));

// The conversation card has its own tests (components/conversation.test.jsx).
vi.mock("@/components/conversation", () => ({ ConversationCard: () => null }));

const { TeamsPage } = await import("@/pages/Teams");

const activity = { agents: [{ agent: "claude-1" }, { agent: "claude-2" }, { agent: "claude-3" }] };

// jsdom has no <dialog> modal API: open and close it plainly.
HTMLDialogElement.prototype.showModal ||= function showModal() { this.open = true; };
HTMLDialogElement.prototype.close ||= function close() { this.open = false; };

afterEach(() => { cleanup(); calls.length = 0; fail = null; });

const shop = { team: { id: "t_0123456789abcdef", name: "shop", agents: ["claude-2", "claude-3"], leaderAgent: "claude-3",
  members: [{ sessionId: "cc-a", agent: "claude-3", role: "leader" }, { sessionId: "cc-b", agent: "claude-2", role: "member" }] } };
const adhoc = { team: { id: "t_1111111111111111", name: "adhoc", members: [{ sessionId: "cc-c", agent: "claude-1", role: "leader" }] } };

describe("TeamsPage", () => {
  it("offers a local agent as member and as leader of a new team", async () => {
    teams = [];
    render(<TeamsPage activity={{ agents: [{ agent: "claude-1" }, { agent: "claude-local-1", local: true }] }} admin onSignedOut={() => {}} />);
    fireEvent.click(await screen.findByRole("button", { name: "New team" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "claude-local-1" }));
    expect(screen.getByRole("radio", { name: "claude-local-1" })).toBeTruthy();
  });

  it("lists standing teams with agents, chosen leader and members; agent-formed teams read-only", async () => {
    teams = [shop, adhoc];
    render(<TeamsPage activity={activity} admin onSignedOut={() => {}} />);
    // One tab per team; the first one shows.
    expect((await screen.findAllByRole("tab")).map((t) => t.textContent)).toEqual(["shop2 sessions", "adhoc1 session", "All messages"]);
    const card = document.querySelector("[data-team]");
    expect(card.dataset.team).toBe("t_0123456789abcdef");
    expect(within(card).getByText(/Leader: claude-3/)).toBeTruthy();
    expect(within(card).getAllByText("claude-2").length).toBeGreaterThan(0);
    expect(within(card).getByRole("button", { name: "Edit" })).toBeTruthy();
    // A session starts for the team on its leader, without an existing one.
    expect(within(card).getByRole("link", { name: "Start session" }).getAttribute("href"))
      .toBe("#/teams/new?agent=claude-3&team=t_0123456789abcdef");
    fireEvent.mouseDown(screen.getByRole("tab", { name: /adhoc/ }));
    const other = document.querySelector("[data-team]");
    expect(within(other).queryByRole("button", { name: "Edit" })).toBeNull();
    expect(within(other).queryByRole("link", { name: "Start session" })).toBeNull();
    expect(within(other).getByText(/formed by its agents/)).toBeTruthy();
  });

  it("creates a team from the stack's agents", async () => {
    teams = [];
    render(<TeamsPage activity={activity} admin onSignedOut={() => {}} />);
    fireEvent.click(await screen.findByRole("button", { name: "New team" }));
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "docs" } });
    fireEvent.click(screen.getByRole("checkbox", { name: "claude-1" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "claude-3" }));
    fireEvent.click(screen.getByRole("radio", { name: "claude-3" }));
    fireEvent.click(screen.getByRole("button", { name: "Create team" }));
    await waitFor(() => expect(calls.find((c) => c.method === "POST")).toBeTruthy());
    expect(calls.find((c) => c.method === "POST")).toEqual({ path: "/api/phei/teams", method: "POST",
      body: { name: "docs", agents: ["claude-1", "claude-3"], leaderAgent: "claude-3" } });
  });

  it("edits only what changed and shows phei's message", async () => {
    teams = [shop];
    render(<TeamsPage activity={activity} admin onSignedOut={() => {}} />);
    fireEvent.click(await screen.findByRole("button", { name: "Edit" }));
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "taken" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/already have a team called taken/)).toBeTruthy();
    expect(calls.find((c) => c.method === "PATCH")).toEqual({ path: "/api/phei/teams/t_0123456789abcdef", method: "PATCH", body: { name: "taken" } });
  });

  it("deletes after confirming", async () => {
    teams = [shop];
    render(<TeamsPage activity={activity} admin onSignedOut={() => {}} />);
    fireEvent.click(await screen.findByRole("button", { name: "Delete" }));
    expect(calls.find((c) => c.method === "DELETE")).toBeUndefined();
    fireEvent.click(screen.getByRole("button", { name: "Delete team" }));
    await waitFor(() => expect(calls.find((c) => c.method === "DELETE")?.path).toBe("/api/phei/teams/t_0123456789abcdef"));
  });

  it("explains when phei is unreachable", async () => {
    fail = "phei: connection refused";
    render(<TeamsPage activity={activity} admin onSignedOut={() => {}} />);
    expect(await screen.findByText(/phei: connection refused/)).toBeTruthy();
    expect(screen.queryByText(/No teams/)).toBeNull();
  });
  it("shows what each team session does and the open tasks, and refreshes", async () => {
    const spy = vi.spyOn(globalThis, "setInterval");
    teams = [{ ...shop,
      peers: [{ sessionId: "cc-a", agent: "claude-3", role: "leader", label: "claude-3", info: { state: "working" }, run: { title: "Port the API" } }],
      tasks: [{ status: "open" }, { status: "assigned" }, { status: "done" }] }];
    render(<TeamsPage activity={activity} admin onSignedOut={() => {}} />);
    await screen.findAllByRole("tab");
    const card = document.querySelector("[data-team]");
    expect(within(card).getByText(/Port the API/)).toBeTruthy();
    expect(within(card).getByText("working")).toBeTruthy();
    expect(within(card).getByRole("heading", { name: "Open tasks" }).nextElementSibling.children.length).toBe(2);
    expect(spy.mock.calls.some((c) => c[1] === 10000)).toBe(true);
    spy.mockRestore();
  });

  it("shows a task's spec and its worker's report (#110)", async () => {
    teams = [{ ...shop, peers: [], tasks: [
      { id: "k_1", title: "Add the index", status: "done", updated: "2026-12-12T10:00:00Z",
        spec: { goal: "Add a users.email index", scope: ["shop/db"], doneWhen: "go test ./db/... passes" },
        report: { summary: "Added it", branch: "db", commit: "abc123", verified: "go test ./db/...", evidence: "ok shop/db 0.4s",
          openQuestions: ["Backfill now?"] } },
      { id: "k_2", title: "Old style", status: "failed", updated: "2026-12-11T10:00:00Z", instructions: "Do the thing", result: "Could not" },
    ] }];
    render(<TeamsPage activity={activity} onSignedOut={() => {}} />);
    await screen.findAllByRole("tab");
    const card = document.querySelector("[data-team]");
    const items = within(card).getByRole("heading", { name: "Finished tasks" }).nextElementSibling.children;
    expect(items.length).toBe(2);
    expect(items[0].textContent).toContain("Add the index");
    for (const text of ["Add a users.email index", "go test ./db/... passes", "db · abc123", "ok shop/db 0.4s", "Backfill now?"]) {
      expect(within(items[0]).getByText(text, { exact: false })).toBeTruthy();
    }
    expect(within(items[1]).getByText("Do the thing")).toBeTruthy();
    expect(within(items[1]).getByText("Could not")).toBeTruthy();
  });

  it("marks a task stopped at its token budget (#108)", async () => {
    teams = [{ ...shop, peers: [], tasks: [
      { id: "k_3", title: "Port the API", status: "assigned", budget: 10000, budgetUsed: 10400, budgetState: "stopped" },
    ] }];
    render(<TeamsPage activity={activity} onSignedOut={() => {}} />);
    await screen.findAllByRole("tab");
    const card = document.querySelector("[data-team]");
    const item = within(card).getByRole("heading", { name: "Open tasks" }).nextElementSibling.children[0];
    expect(within(item).getByText("over budget")).toBeTruthy();
    expect(within(item).getByText(/stopped at its budget of 10k/)).toBeTruthy();
  });

  it("shows a done task's check run again", async () => {
    teams = [{ ...shop, peers: [], tasks: [
      { id: "k_5", title: "Add the index", status: "done", updated: "2026-12-28T10:00:00Z",
        check: { state: "fail", command: "go test ./db/...", commit: "abc1234def5678aa", exit: 1, tail: "--- FAIL: TestIndex" } },
      { id: "k_6", title: "Write docs", status: "done", updated: "2026-12-28T09:00:00Z", check: { state: "not_runnable", tail: "no command" } },
    ] }];
    render(<TeamsPage activity={activity} onSignedOut={() => {}} />);
    await screen.findAllByRole("tab");
    const items = within(document.querySelector("[data-team]")).getByRole("heading", { name: "Finished tasks" }).nextElementSibling.children;
    expect(within(items[0]).getAllByText("check failed", { exact: false }).length).toBe(2); // badge and details
    expect(within(items[0]).getByText("go test ./db/...")).toBeTruthy();
    expect(within(items[0]).getByText("abc1234def56")).toBeTruthy();
    expect(within(items[0]).getByText("--- FAIL: TestIndex")).toBeTruthy();
    expect(within(items[1]).getAllByText("no command to check").length).toBe(1); // no badge, only details
  });

  it("shows a playbook team by role, with how phei placed its tasks", async () => {
    const playbook = { id: "pb_0123456789abcdef", name: "feature", version: 4, spec: { roles: [
      { name: "lead", agents: ["claude-3"] },
      { name: "builder", agents: ["claude-2", "claude-4"], tier: "by_rule", seats: 3 },
      { name: "reviewer", agents: ["claude-5"], tier: "large", review: true },
    ] } };
    teams = [{ ...shop, team: { ...shop.team, agents: ["claude-2", "claude-3", "claude-4", "claude-5"], playbook }, peers: [], tasks: [
      { id: "k_1", title: "Fix the README", status: "failed", updated: "2026-12-28T08:00:00Z", spawnAgent: "claude-2", role: "builder", tier: "small", rule: "rule 1 (kind docs) → small" },
      { id: "k_2", title: "Fix the README", status: "done", updated: "2026-12-28T09:00:00Z", spawnAgent: "claude-4", role: "builder", escalatedFrom: "k_1",
        rule: "escalated after 1 of 2 failures", review: "k_3", reviewState: "pending" },
      { id: "k_3", title: "Review: Fix the README", status: "assigned", spawnAgent: "claude-5", role: "reviewer", tier: "large", reviewOf: "k_2" },
    ] }];
    render(<TeamsPage activity={activity} onSignedOut={() => {}} />);
    await screen.findAllByRole("tab");
    const card = document.querySelector("[data-team]");
    expect(within(card).getByText("Playbook feature, version 4")).toBeTruthy();
    expect(card.querySelector("[data-role='builder']").textContent).toContain("by the rules · 0 of 3 seats busy");
    expect(card.querySelector("[data-role='reviewer']").textContent).toContain("large · 1 of 1 seat busy · reviews done tasks");
    expect(card.querySelector("[data-role='lead']").textContent).toContain("leads");
    const finished = within(card).getByRole("heading", { name: "Finished tasks" }).nextElementSibling.children;
    const retry = [...finished].find((li) => li.textContent.includes("in review"));
    expect(within(retry).getByText("retry")).toBeTruthy();
    expect(within(retry).getByText(/Attempt 2, after k_1 \(small\) failed/)).toBeTruthy();
    expect(within(retry).getByText(/claude-5 in k_3/)).toBeTruthy();
    const open = within(card).getByRole("heading", { name: "Open tasks" }).nextElementSibling.children[0];
    expect(within(open).getByText("Reviews “Fix the README”")).toBeTruthy();
    expect(within(open).getByText(/Role reviewer, large tier/)).toBeTruthy();
  });

  it("says why a circuit breaker stopped a task (#108)", async () => {
    teams = [{ ...shop, peers: [], tasks: [
      { id: "k_4", title: "Fix CI", status: "assigned", breaker: "`go test ./...` failed 4 times" },
    ] }];
    render(<TeamsPage activity={activity} onSignedOut={() => {}} />);
    await screen.findAllByRole("tab");
    const item = within(document.querySelector("[data-team]")).getByRole("heading", { name: "Open tasks" }).nextElementSibling.children[0];
    expect(within(item).getByText("stopped")).toBeTruthy();
    expect(within(item).getByText(/failed 4 times\. Split it/)).toBeTruthy();
  });

  it("sets how the leader may start sessions", async () => {
    teams = [{ team: { ...shop.team, spawn: { mode: "ask", max: 3 } } }];
    render(<TeamsPage activity={activity} admin onSignedOut={() => {}} />);
    await screen.findAllByRole("tab");
    const card = document.querySelector("[data-team]");
    expect(within(card).getByText(/starts sessions after you allow each, at most 3/)).toBeTruthy();
    fireEvent.click(within(card).getByRole("button", { name: "Edit" }));
    expect(screen.getByRole("radio", { name: "Ask me first" }).checked).toBe(true);
    fireEvent.click(screen.getByRole("radio", { name: "Without asking" }));
    fireEvent.change(screen.getByLabelText("At most at a time"), { target: { value: "5" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls.find((c) => c.method === "PATCH")).toBeTruthy());
    expect(calls.find((c) => c.method === "PATCH").body).toEqual({ spawn: { mode: "free", max: 5 } });
  });

  it("marks sessions the leader spawned, with their task", async () => {
    teams = [{ ...shop, tasks: [{ id: "k_1", title: "Fix the tests", spawnAgent: "claude-2", assignee: "cc-b", status: "assigned" }] }];
    render(<TeamsPage activity={activity} admin onSignedOut={() => {}} />);
    await screen.findAllByRole("tab");
    // Right under its leader, indented, with its task.
    const rows = [...document.querySelectorAll("[data-session]")];
    expect(rows.map((r) => r.dataset.session)).toEqual(["cc-a", "cc-b"]);
    expect(rows[1].closest("li").className).toContain("ml-5");
    expect(rows[1].textContent).toContain("spawned");
    expect(rows[1].textContent).toContain("Task: Fix the tests");
  });

  it("shows the teams to a user who is not an admin, without the controls to change them", async () => {
    teams = [{ ...shop, peers: [{ sessionId: "cc-b", agent: "claude-2", role: "member", info: { state: "working" } }] }, adhoc];
    render(<TeamsPage activity={activity} onSignedOut={() => {}} />);
    await screen.findAllByRole("tab");
    expect(screen.getByText(/Only an admin can change teams\./)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "New team" })).toBeNull();
    fireEvent.mouseDown(screen.getByRole("tab", { name: /shop/ }));
    const card = document.querySelector("[data-team]");
    for (const name of ["Edit", "Delete", /Make .* the leader/]) expect(within(card).queryByRole("button", { name })).toBeNull();
    // Starting a session for the team stays; its flow shows, but does not change.
    expect(within(card).getByRole("link", { name: "Start session" })).toBeTruthy();
    expect((await within(card).findByRole("checkbox", { name: "pstack" })).disabled).toBe(true);
    fireEvent.mouseDown(screen.getByRole("tab", { name: /adhoc/ }));
    const other = document.querySelector("[data-team]");
    expect(within(other).queryByRole("button", { name: "Add agents" })).toBeNull();
    expect(within(other).queryByRole("button", { name: "Delete" })).toBeNull();
    expect(calls.filter((c) => c.method !== "GET")).toEqual([]);
  });

  it("tells a user who is not an admin who makes teams", async () => {
    teams = [];
    render(<TeamsPage activity={activity} onSignedOut={() => {}} />);
    expect(await screen.findByText("An admin makes them from the agents.")).toBeTruthy();
  });
});
