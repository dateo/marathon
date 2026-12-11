import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, fireEvent, within, waitFor } from "@testing-library/react";

const calls = [];
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path, body) => { calls.push({ path, body }); return {}; }),
}));
const { TeamBoard } = await import("@/components/teamboard");
const { teamRoster, talkPairs } = await import("@/lib/teamboard");

afterEach(() => { cleanup(); calls.length = 0; });

const A = "cc-aaaaaaaa-0000-4000-8000-000000000001", B = "cc-bbbbbbbb-0000-4000-8000-000000000002", C = "cc-cccccccc-0000-4000-8000-000000000003";
const view = {
  team: { id: "t_1", name: "shop", agents: ["claude-1", "claude-2", "claude-3"], leaderAgent: "claude-1",
    members: [{ sessionId: C, agent: "claude-3", role: "member" }, { sessionId: B, agent: "claude-2", role: "member" }, { sessionId: A, agent: "claude-1", role: "leader" }] },
  peers: [{ sessionId: C, info: { state: "idle" }, run: { title: "Docs" } }],
  tasks: [{ id: "k_1", title: "Cache the cart totals", spawnAgent: "claude-2", assignee: B, status: "assigned" }, { id: "k_2", title: "Load test", status: "open" }],
};
const activity = { agents: [
  { agent: "claude-1", sessions: [{ sessionId: A.slice(3), title: "Checkout retries", status: "busy", step: "Running the tests" }] },
  { agent: "claude-2", sessions: [{ sessionId: B.slice(3), title: "Cart cache", status: "waiting", waiting: "permission" }] },
] };
const msg = (id, from, fromAgent, to, toAgent, kind, text, min) => ({ id, fromSession: from, fromAgent, toSession: to, toAgent, kind, text,
  created: `2026-12-03T10:${String(min).padStart(2, "0")}:00Z`, delivered: `2026-12-03T10:${String(min).padStart(2, "0")}:05Z` });
const conversation = {
  messages: [
    msg("m1", A, "claude-1", B, "claude-2", "task", "Cache the cart totals per session", 1),
    msg("m2", B, "claude-2", A, "claude-1", "result", "Done, 40 % fewer queries", 5),
    msg("m3", A, "claude-1", C, "claude-3", "note", "Write it up in the docs", 6),
    msg("m4", "", "", A, "claude-1", "prompt", "Ship it after lunch", 7),
  ],
  sessions: [{ id: A, agent: "claude-1" }, { id: B, agent: "claude-2" }, { id: C, agent: "claude-3", closed: true }],
};

describe("teamRoster and talkPairs", () => {
  it("puts the leader first, its spawned sessions under it, then the others, with what each does now", () => {
    const r = teamRoster(view, activity, conversation.messages);
    expect(r.map((x) => [x.agent, x.depth, x.state])).toEqual([["claude-1", 0, "working"], ["claude-2", 1, "waiting"], ["claude-3", 0, "idle"]]);
    expect(r[0]).toMatchObject({ title: "Checkout retries", step: "Running the tests", sent: 2, received: 2 });
    expect(r[1]).toMatchObject({ spawned: true, task: "Cache the cart totals", step: "" });
    expect(r[2]).toMatchObject({ title: "Docs", live: false });
  });
  it("counts who wrote to whom, newest first, you included", () => {
    expect(talkPairs(conversation.messages).map((p) => [p.fromAgent || "you", p.toAgent, p.count])).toEqual([
      ["you", "claude-1", 1], ["claude-1", "claude-3", 1], ["claude-2", "claude-1", 1], ["claude-1", "claude-2", 1]]);
  });
});

describe("TeamBoard", () => {
  const show = () => render(<TeamBoard view={view} activity={activity} conversation={conversation} onSignedOut={() => {}} />);

  it("shows each message as sender → recipient with their session titles", () => {
    show();
    const list = screen.getByRole("list", { name: "Messages" });
    const first = within(list).getAllByRole("listitem")[0];
    expect(first.textContent).toMatch(/claude-1leaderCheckout retries.*claude-2Cart cache.*Task/);
    expect(within(list).getAllByRole("listitem")[3].textContent).toMatch(/^You/);
  });

  it("filters the conversation by a session or by a pair, and back", () => {
    show();
    const messages = () => within(screen.getByRole("list", { name: "Messages" })).getAllByRole("listitem").map((li) => li.dataset.message);
    fireEvent.click(within(document.querySelector(`[data-session="${C}"]`)).getAllByRole("button")[0]);
    expect(messages()).toEqual(["m3"]);
    fireEvent.click(screen.getByRole("button", { name: "Show all" }));
    expect(messages()).toEqual(["m1", "m2", "m3", "m4"]);
    const pairs = within(screen.getByRole("list", { name: "Who talks to whom" })).getAllByRole("button");
    fireEvent.click(pairs[3]); // claude-1 → claude-2
    expect(messages()).toEqual(["m1"]);
    expect(screen.getByText("1 of 4 messages, the last day")).toBeTruthy();
  });

  it("writes to a session of the team that phei can reach; a picked session is the recipient", async () => {
    show();
    const to = screen.getByLabelText("To");
    expect([...to.options].map((o) => o.textContent)).toEqual(["Choose a session…", "claude-1 (leader) · Checkout retries", "claude-2 · Cart cache"]);
    fireEvent.click(within(document.querySelector(`[data-session="${B}"]`)).getAllByRole("button")[0]);
    expect(to.value).toBe(B);
    fireEvent.change(screen.getByLabelText("Message"), { target: { value: "Also the wishlist" } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(calls.at(-1)).toEqual({ path: "/api/phei/conversation", body: { session: B, text: "Also the wishlist" } }));
  });
});

const formed = (members) => ({ team: { id: "t_2", name: "research", members }, peers: [], tasks: [] });

describe("TeamBoard of a team its agents formed", () => {

  it("offers to add agents when a leader formed it, which makes it a standing team", () => {
    const onEdit = vi.fn();
    render(<TeamBoard view={formed([{ sessionId: A, agent: "claude-1", role: "leader" }])} activity={activity} conversation={{ messages: [], sessions: [] }}
      admin onEdit={onEdit} onDelete={() => {}} onSignedOut={() => {}} />);
    fireEvent.click(screen.getByRole("button", { name: "Add agents" }));
    expect(onEdit).toHaveBeenCalled();
    expect(screen.queryByRole("button", { name: "Start session" })).toBeNull();
  });

  it("without a leader it offers only to delete it, as one left behind with gone sessions", () => {
    const onDelete = vi.fn();
    render(<TeamBoard view={formed([{ sessionId: "J4LHZJXKOYHAXYVKZCYZY2E5IN", agent: "claude-1", role: "member" }])} activity={activity}
      conversation={{ messages: [], sessions: [] }} admin onEdit={() => {}} onDelete={onDelete} onSignedOut={() => {}} />);
    expect(screen.queryByRole("button", { name: "Add agents" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Delete" }));
    expect(onDelete).toHaveBeenCalled();
  });
});

describe("TeamBoard for a user who is not an admin", () => {
  it("offers no team changes: no add agents, delete or make leader", () => {
    render(<TeamBoard view={formed([{ sessionId: A, agent: "claude-1", role: "leader" }])} activity={activity} conversation={{ messages: [], sessions: [] }}
      onEdit={() => {}} onDelete={() => {}} onSignedOut={() => {}} />);
    expect(screen.queryByRole("button", { name: "Add agents" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Delete" })).toBeNull();
    cleanup();
    render(<TeamBoard view={view} activity={activity} conversation={conversation} onLead={() => {}} onSignedOut={() => {}} />);
    expect(screen.queryAllByRole("button", { name: /^Make .* the leader$/ })).toEqual([]);
  });
});

describe("TeamBoard leader", () => {
  it("makes a member the leader; not the leader itself, nor a spawned session", () => {
    const onLead = vi.fn();
    render(<TeamBoard view={view} activity={activity} conversation={conversation} admin onLead={onLead} onSignedOut={() => {}} />);
    const buttons = screen.getAllByRole("button", { name: /^Make .* the leader$/ });
    expect(buttons.map((b) => b.getAttribute("aria-label"))).toEqual(["Make claude-3 Docs the leader"]);
    fireEvent.click(buttons[0]);
    expect(onLead).toHaveBeenCalledWith(C);
  });
});
