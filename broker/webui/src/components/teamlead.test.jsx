import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, fireEvent, waitFor, within } from "@testing-library/react";

const calls = [];
let answers = {};
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path, body, method) => {
    const key = body === undefined ? path : `${method || "POST"} ${path}`;
    calls.push({ key, body });
    const a = answers[key];
    if (a instanceof Error) throw a;
    return a ?? {};
  }),
}));
const { LeadTaskForm, TeamTasks, leadTree } = await import("@/components/teamlead");

afterEach(() => { cleanup(); calls.length = 0; answers = {}; });

const fill = (label, value, root = screen) => fireEvent.change(root.getByLabelText(label), { target: { value } });
const team = { id: "t_1", agents: ["claude-1", "claude-2", "worker:box"], leaderAgent: "claude-1" };

describe("LeadTaskForm", () => {
  it("gives a running leader the task, without a folder", async () => {
    const sent = vi.fn(), closed = vi.fn();
    render(<LeadTaskForm team="t_1" leaderAgent="claude-1" leaderRunning onSent={sent} onClose={closed} />);
    expect(screen.queryByLabelText("Folder")).toBeNull();
    const give = screen.getByRole("button", { name: "Give the task" });
    expect(give.disabled).toBe(true);
    fill("Title", "Login page");
    fill("What to do", "Ship the login page.");
    fill("Done when", "go test ./... passes");
    fireEvent.click(give);
    await waitFor(() => expect(sent).toHaveBeenCalledTimes(1));
    expect(closed).toHaveBeenCalledTimes(1);
    expect(calls).toEqual([{ key: "POST /api/phei/teams/t_1/tasks",
      body: { title: "Login page", spec: { goal: "Ship the login page.", doneWhen: "go test ./... passes" } } }]);
  });

  it("asks for the folder to start the leader in, offering its folders", async () => {
    answers["/api/new-session/folders?agent=claude-1"] = [{ path: "/w/shop", recent: true }, { path: "/w/docs", recent: false }];
    render(<LeadTaskForm team="t_1" leaderAgent="claude-1" leaderRunning={false} />);
    expect(screen.getByText(/phei starts claude-1 in the folder below/)).toBeTruthy();
    await waitFor(() => expect(screen.getByLabelText("Folder").value).toBe("/w/shop"));
    expect([...document.querySelectorAll("datalist option")].map((o) => o.value)).toEqual(["/w/shop", "/w/docs"]);
    fill("Title", "Login page");
    fill("What to do", "Ship it.");
    fill("Done when", "go test ./... passes");
    fill("Folder", "docs");
    expect(screen.getByRole("button", { name: "Give the task" }).disabled).toBe(true); // not a path
    fill("Folder", "/w/docs");
    fireEvent.click(screen.getByRole("button", { name: "Give the task" }));
    await waitFor(() => expect(calls.at(-1).key).toBe("POST /api/phei/teams/t_1/tasks"));
    expect(calls.at(-1).body.root).toBe("/w/docs");
  });

  it("shows the folder when phei sees no leader after all", async () => {
    answers["POST /api/phei/teams/t_1/tasks"] = new Error("invalid: no session leads team shop: give the folder (a git repository) to start claude-1 in");
    render(<LeadTaskForm team="t_1" leaderAgent="claude-1" leaderRunning />);
    fill("Title", "Login page");
    fill("What to do", "Ship it.");
    fill("Done when", "go test ./... passes");
    fireEvent.click(screen.getByRole("button", { name: "Give the task" }));
    expect(await screen.findByText(/give the folder/)).toBeTruthy();
    expect(screen.getByLabelText("Folder")).toBeTruthy();
  });
});

describe("TeamTasks", () => {
  const tasks = [
    { id: "k_1", lead: true, title: "Login page", status: "assigned", assignee: "cc-l", created: "2026-12-28T10:00:00Z" },
    { id: "k_2", parent: "k_1", title: "Form", status: "done", spawnAgent: "claude-2" },
    { id: "k_3", parent: "k_1", title: "Copy", status: "open" },
    { id: "k_4", title: "Unrelated", status: "open" },
    { id: "k_5", lead: true, title: "Older", status: "done", created: "2026-12-27T10:00:00Z" },
    { id: "k_6", title: "Taken", status: "assigned", assignee: "cc-x" },
    { id: "k_7", title: "Old fix", status: "done", updated: "2026-12-27T10:00:00Z" },
  ];

  it("splits tasks for the leader from the rest", () => {
    const { leads, rest } = leadTree(tasks);
    expect(leads.map((l) => l.k.id)).toEqual(["k_1", "k_5"]);
    expect(leads[0].subs.map((s) => s.id)).toEqual(["k_2", "k_3"]);
    expect(rest.map((k) => k.id)).toEqual(["k_4", "k_6", "k_7"]);
  });

  it("lists tasks for the leader with what was handed out, then open and finished", () => {
    render(<TeamTasks team={team} tasks={tasks} names={new Map()} admin leaderAgent="claude-1" />);
    expect(screen.getByText("2 nobody took")).toBeTruthy();
    const first = document.querySelector("[data-lead='k_1']");
    expect(within(first).getByText("2 handed out, 1 done")).toBeTruthy();
    const subs = within(first).getByRole("list", { name: "Handed out for Login page" });
    expect(within(subs).getByText("Form")).toBeTruthy();
    expect(within(document.querySelector("[data-lead='k_5']")).getByText("Nothing handed out yet")).toBeTruthy();
    const open = screen.getByRole("list", { name: "Open tasks" });
    expect([...open.children].map((li) => li.querySelector("summary").textContent)).toEqual([
      expect.stringContaining("Unrelated"), expect.stringContaining("Taken")]);
    expect(within(screen.getByRole("list", { name: "Finished tasks" })).getByText("Old fix")).toBeTruthy();
    // Start only on open tasks nobody took: Copy (handed out) and Unrelated.
    expect(screen.getAllByRole("button", { name: /^Start / }).map((b) => b.getAttribute("aria-label"))).toEqual(["Start Copy", "Start Unrelated"]);
  });

  it("starts an open task on the agent chosen", async () => {
    answers["/api/new-session/folders?agent=claude-2"] = [{ path: "/w/shop", recent: true }];
    const reload = vi.fn();
    render(<TeamTasks team={team} tasks={tasks} names={new Map()} admin leaderAgent="claude-1" onReload={reload} />);
    fireEvent.click(screen.getByRole("button", { name: "Start Unrelated" }));
    const form = screen.getByRole("form", { name: "Start Unrelated" });
    const agent = within(form).getByLabelText("Agent");
    expect(agent.value).toBe("claude-2"); // not the leader, by default
    expect([...agent.options].map((o) => o.value)).toEqual(["claude-1", "claude-2"]); // no workers
    fireEvent.click(within(form).getByRole("button", { name: "Start session" }));
    await waitFor(() => expect(reload).toHaveBeenCalledTimes(1));
    expect(calls.at(-1)).toEqual({ key: "POST /api/phei/teams/tasks/k_4/start", body: { agent: "claude-2" } });
  });

  it("sends the folder when one is given, and shows phei's error", async () => {
    answers["POST /api/phei/teams/tasks/k_4/start"] = new Error("invalid: give the folder (a git repository) to start claude-2 in");
    render(<TeamTasks team={team} tasks={tasks} names={new Map()} admin leaderAgent="claude-1" />);
    fireEvent.click(screen.getByRole("button", { name: "Start Unrelated" }));
    const form = screen.getByRole("form", { name: "Start Unrelated" });
    fill("Folder", "/w/other", within(form));
    fireEvent.click(within(form).getByRole("button", { name: "Start session" }));
    expect(await within(form).findByText(/give the folder/)).toBeTruthy();
    expect(calls.at(-1).body).toEqual({ agent: "claude-2", root: "/w/other" });
  });

  it("offers nothing to change to someone who is no admin", () => {
    render(<TeamTasks team={team} tasks={tasks} names={new Map()} leaderAgent="claude-1" />);
    expect(screen.queryAllByRole("button", { name: /^Start / })).toEqual([]);
  });

  it("says when there are no tasks", () => {
    render(<TeamTasks team={team} tasks={[]} names={new Map()} admin leaderAgent="claude-1" />);
    expect(screen.getByText(/No tasks yet\. Give the team one with New task for the team\./)).toBeTruthy();
  });
});

describe("Continue", () => {
  const tasks = [
    { id: "k_1", lead: true, title: "Login page", status: "assigned", assignee: "cc-l", created: "2026-12-28T10:00:00Z" },
    { id: "k_6", title: "Taken", status: "assigned", assignee: "cc-x" },
    { id: "k_4", title: "Unrelated", status: "open" },
  ];

  it("continues an assigned task, and only for an admin", async () => {
    answers["POST /api/teams/tasks/k_6/continue"] = { ok: true, agent: "claude-2" };
    const reload = vi.fn();
    render(<TeamTasks team={team} tasks={tasks} names={new Map()} admin leaderAgent="claude-1" onReload={reload} />);
    expect(screen.getAllByRole("button", { name: /^Continue / }).map((b) => b.getAttribute("aria-label"))).toEqual(["Continue Login page", "Continue Taken"]);
    fireEvent.click(screen.getByRole("button", { name: "Continue Taken" }));
    await waitFor(() => expect(reload).toHaveBeenCalledTimes(1));
    expect(calls.at(-1)).toEqual({ key: "POST /api/teams/tasks/k_6/continue", body: {} });
    cleanup();
    render(<TeamTasks team={team} tasks={tasks} names={new Map()} leaderAgent="claude-1" />);
    expect(screen.queryAllByRole("button", { name: /^Continue / })).toEqual([]);
  });

  it("shows why it could not continue", async () => {
    answers["POST /api/teams/tasks/k_6/continue"] = new Error("no agent of the stack has the session 33333333");
    render(<TeamTasks team={team} tasks={tasks} names={new Map()} admin leaderAgent="claude-1" />);
    fireEvent.click(screen.getByRole("button", { name: "Continue Taken" }));
    expect(await screen.findByText(/no agent of the stack has the session/)).toBeTruthy();
  });
});
