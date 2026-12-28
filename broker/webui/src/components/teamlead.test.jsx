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
const { LeadTaskForm, LeadTasks, leadTree } = await import("@/components/teamlead");

afterEach(() => { cleanup(); calls.length = 0; answers = {}; });

const fill = (label, value) => fireEvent.change(screen.getByLabelText(label), { target: { value } });

describe("LeadTaskForm", () => {
  it("gives a running leader the task, without a folder", async () => {
    const sent = vi.fn();
    render(<LeadTaskForm team="t_1" leaderAgent="claude-1" leaderRunning onSent={sent} />);
    fireEvent.click(screen.getByRole("button", { name: "New task for the team" }));
    expect(screen.queryByLabelText("Folder")).toBeNull();
    const give = screen.getByRole("button", { name: "Give the task" });
    expect(give.disabled).toBe(true);
    fill("Title", "Login page");
    fill("What to do", "Ship the login page.");
    fill("Done when", "go test ./... passes");
    fireEvent.click(give);
    await waitFor(() => expect(sent).toHaveBeenCalledTimes(1));
    expect(calls).toEqual([{ key: "POST /api/phei/teams/t_1/tasks",
      body: { title: "Login page", spec: { goal: "Ship the login page.", doneWhen: "go test ./... passes" } } }]);
  });

  it("asks for the folder to start the leader in, offering its folders", async () => {
    answers["/api/new-session/folders?agent=claude-1"] = [{ path: "/w/shop", recent: true }, { path: "/w/docs", recent: false }];
    render(<LeadTaskForm team="t_1" leaderAgent="claude-1" leaderRunning={false} />);
    fireEvent.click(screen.getByRole("button", { name: "New task for the team" }));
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
    fireEvent.click(screen.getByRole("button", { name: "New task for the team" }));
    fill("Title", "Login page");
    fill("What to do", "Ship it.");
    fill("Done when", "go test ./... passes");
    fireEvent.click(screen.getByRole("button", { name: "Give the task" }));
    expect(await screen.findByText(/give the folder/)).toBeTruthy();
    expect(screen.getByLabelText("Folder")).toBeTruthy();
  });
});

describe("LeadTasks", () => {
  const tasks = [
    { id: "k_1", lead: true, title: "Login page", status: "assigned", created: "2026-12-28T10:00:00Z" },
    { id: "k_2", parent: "k_1", title: "Form", status: "done", spawnAgent: "claude-2" },
    { id: "k_3", parent: "k_1", title: "Copy", status: "open" },
    { id: "k_4", title: "Unrelated", status: "open" },
    { id: "k_5", lead: true, title: "Older", status: "done", created: "2026-12-27T10:00:00Z" },
  ];

  it("splits tasks for the leader from the rest", () => {
    const { leads, rest } = leadTree(tasks);
    expect(leads.map((l) => l.k.id)).toEqual(["k_1", "k_5"]);
    expect(leads[0].subs.map((s) => s.id)).toEqual(["k_2", "k_3"]);
    expect(rest.map((k) => k.id)).toEqual(["k_4"]);
  });

  it("lists each with what was handed out for it", () => {
    const { leads } = leadTree(tasks);
    render(<LeadTasks leads={leads} names={new Map()} tasks={tasks} />);
    const first = document.querySelector("[data-lead='k_1']");
    expect(within(first).getByText("2 handed out, 1 done")).toBeTruthy();
    const subs = within(first).getByRole("list", { name: "Handed out for Login page" });
    expect(within(subs).getByText("Form")).toBeTruthy();
    expect(within(subs).getByText("Copy")).toBeTruthy();
    expect(within(document.querySelector("[data-lead='k_5']")).getByText("Nothing handed out yet")).toBeTruthy();
  });
});
