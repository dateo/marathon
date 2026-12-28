import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, fireEvent, waitFor, within } from "@testing-library/react";

const calls = [];
let answers = {};
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path, body, method) => {
    const key = body === undefined ? path : `${method || "POST"} ${path}`;
    calls.push(key);
    const a = answers[key];
    if (a instanceof Error) throw a;
    return a ?? {};
  }),
}));
const { TeamTuning } = await import("@/components/teamtuning");

afterEach(() => { cleanup(); calls.length = 0; answers = {}; });

const tier = { id: "s_0000000000000001", type: "tier", title: 'Use small for "docs" tasks', why: "small held up on 9 of 10 docs tasks.", saving: 0.44, state: "open" };
const trial = { id: "s_0000000000000002", type: "trial", title: 'Try small on "bug" tasks', why: "A trial runs every 3rd bug task on small.", state: "open" };
const applied = { id: "s_0000000000000003", type: "seats", title: "Raise spawn seats of playbook feature from 3 to 4", state: "applied", decided: "2026-12-28T09:00:00Z", by: "ada@example.org" };
const list = { open: [tier, trial], decided: [applied], tuned: "2026-12-28T10:00:00Z", playbook: "pb_0123456789abcdef" };

describe("TeamTuning", () => {
  it("lists suggestions; an admin applies, starts a trial and undoes", async () => {
    answers["/api/teams/t_1/suggestions"] = list;
    const changed = vi.fn();
    render(<TeamTuning team="t_1" admin onChanged={changed} />);
    const card = await screen.findByText('Use small for "docs" tasks');
    const item = card.closest("[data-suggestion]");
    expect(within(item).getByText("Cheaper tier")).toBeTruthy();
    expect(within(item).getByText("saves about 44 %")).toBeTruthy();
    fireEvent.click(within(item).getByRole("button", { name: "Apply" }));
    await waitFor(() => expect(calls).toContain("POST /api/teams/suggestions/s_0000000000000001/apply"));
    await waitFor(() => expect(changed).toHaveBeenCalledTimes(1));

    const t = document.querySelector("[data-suggestion='s_0000000000000002']");
    expect(within(t).getByRole("button", { name: "Start trial" })).toBeTruthy();
    fireEvent.click(within(t).getByRole("button", { name: "Dismiss" }));
    await waitFor(() => expect(calls).toContain("POST /api/teams/suggestions/s_0000000000000002/dismiss"));
    expect(changed).toHaveBeenCalledTimes(1);

    const log = document.querySelector("[data-decided='s_0000000000000003']");
    expect(log.textContent).toContain("ago by ada@example.org");
    fireEvent.click(within(log).getByRole("button", { name: "Undo" }));
    await waitFor(() => expect(calls).toContain("POST /api/teams/suggestions/s_0000000000000003/undo"));
  });

  it("is read-only for others, and shows why an apply was refused", async () => {
    answers["/api/teams/t_1/suggestions"] = list;
    render(<TeamTuning team="t_1" />);
    await screen.findByText('Use small for "docs" tasks');
    expect(screen.queryByRole("button", { name: "Apply" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Undo" })).toBeNull();
    cleanup();

    answers["POST /api/teams/suggestions/s_0000000000000001/apply"] = new Error("changed since: the playbook's rules changed since the suggestion was made");
    render(<TeamTuning team="t_1" admin />);
    fireEvent.click(await screen.findByRole("button", { name: "Apply" }));
    expect(await screen.findByText(/the playbook's rules changed since/)).toBeTruthy();
  });

  it("moves a task under usage pressure, with no undo after", async () => {
    const move = { id: "s_0000000000000005", type: "move", title: 'Move "Port the API" from claude-2 to claude-3', why: "claude-2 is at 86 % of its 5-hour window.", state: "open",
      after: { move: { task: "k_1", from: "claude-2", to: "claude-3" } } };
    answers["/api/teams/t_1/suggestions"] = { open: [move], decided: [{ ...move, id: "s_0000000000000006", state: "applied", decided: "2026-12-28T09:00:00Z" }] };
    render(<TeamTuning team="t_1" admin />);
    const item = (await screen.findByText(/claude-2 is at 86 %/)).closest("[data-suggestion]");
    expect(within(item).getByText("Usage pressure")).toBeTruthy();
    fireEvent.click(within(item).getByRole("button", { name: "Move task" }));
    await waitFor(() => expect(calls).toContain("POST /api/teams/suggestions/s_0000000000000005/apply"));
    expect(screen.queryByRole("button", { name: "Undo" })).toBeNull();
  });

  it("lets an admin switch the mode, and shows what the tuner did by itself", async () => {
    const auto = { ...applied, id: "s_0000000000000007", type: "tier", title: 'Use small for "docs" tasks', by: "tuner", watch: "watching" };
    answers["/api/teams/t_1/suggestions"] = { open: [], decided: [auto], mode: "suggest" };
    render(<TeamTuning team="t_1" admin />);
    await screen.findByText('Use small for "docs" tasks');
    const log = document.querySelector("[data-decided='s_0000000000000007']");
    expect(log.textContent).toContain("by the tuner");
    expect(within(log).getByText("watching its next 8 tasks")).toBeTruthy();
    fireEvent.click(screen.getByRole("radio", { name: "Automatic" }));
    await waitFor(() => expect(calls).toContain("PUT /api/teams/t_1/tuning"));
    cleanup();
    answers["/api/teams/t_1/suggestions"] = { open: [tier], decided: [], mode: "off" };
    render(<TeamTuning team="t_1" />);
    expect(await screen.findByText("Tuning: Off")).toBeTruthy();
    expect(screen.getByText("No suggestions for this team.")).toBeTruthy();
  });

  it("says what the tuner needs when it has nothing", async () => {
    answers["/api/teams/t_1/suggestions"] = { open: [], decided: [], playbook: "" };
    render(<TeamTuning team="t_1" />);
    expect(await screen.findByText(/needs a playbook for tier suggestions/)).toBeTruthy();
  });
});
