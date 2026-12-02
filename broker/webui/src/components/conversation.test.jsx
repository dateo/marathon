import { describe, it, expect, afterEach, beforeEach, vi } from "vitest";
import { render, screen, cleanup, fireEvent, waitFor, within } from "@testing-library/react";

let answer = {};
const calls = [];
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path, body, method) => {
    calls.push([path, body, method]);
    if (path === "/api/phei/conversation" && body === undefined) return answer;
    return null;
  }),
}));
const { ConversationCard, teamMatch } = await import("@/components/conversation");

// The agents' conversation: who wrote whom what, filtered by team, and the
// user's own message to a session.

afterEach(cleanup);
beforeEach(() => { calls.length = 0; });

const now = Date.now();
const at = (min) => new Date(now - min * 60000).toISOString();
answer = {
  messages: [
    { id: "m1", kind: "task", text: "Add an index", fromSession: "cc-a", fromAgent: "claude-3", toSession: "cc-b", toAgent: "claude-2", created: at(9), delivered: at(8) },
    { id: "m2", kind: "result", text: "Done on branch db", fromSession: "cc-b", fromAgent: "claude-2", toSession: "cc-a", toAgent: "claude-3", created: at(5) },
    { id: "m3", kind: "note", text: "Lunch?", fromSession: "cc-x", fromAgent: "claude-1", toSession: "cc-y", toAgent: "claude-4", created: at(3) },
    { id: "m4", kind: "prompt", text: "go on", toSession: "cc-b", toAgent: "claude-2", created: at(1) },
  ],
  sessions: [{ id: "cc-b", agent: "claude-2" }, { id: "cc-y", agent: "claude-4" }],
};
const shop = { team: { id: "t_1", name: "shop", agents: ["claude-2", "claude-3"], members: [{ sessionId: "cc-a" }, { sessionId: "cc-b" }] } };

describe("ConversationCard", () => {
  it("shows who wrote whom, oldest first, and filters by team", async () => {
    render(<ConversationCard views={[shop]} onSignedOut={() => {}} />);
    const list = await screen.findByRole("list", { name: "Messages" });
    const items = within(list).getAllByRole("listitem");
    expect(items.map((li) => li.dataset.message)).toEqual(["m1", "m2", "m3", "m4"]);
    expect(within(items[0]).getByText("Task")).toBeTruthy();
    expect(within(items[0]).getByText("Add an index")).toBeTruthy();
    expect(within(items[0]).getByText("delivered")).toBeTruthy();
    expect(within(items[1]).getByText("waiting")).toBeTruthy();
    expect(within(items[3]).getByText("You")).toBeTruthy();
    expect(within(items[3]).getByText("Instruction")).toBeTruthy();

    fireEvent.change(screen.getByLabelText("Team"), { target: { value: "t_1" } });
    expect(within(screen.getByRole("list", { name: "Messages" })).getAllByRole("listitem").map((li) => li.dataset.message)).toEqual(["m1", "m2", "m4"]);
    // Only the team's sessions to write to.
    expect(within(screen.getByLabelText("To")).queryByRole("option", { name: /claude-4/ })).toBeNull();
  });

  it("sends the user's message to a session", async () => {
    render(<ConversationCard views={[]} onSignedOut={() => {}} />);
    const send = await screen.findByRole("button", { name: /Send/ });
    expect(send.disabled).toBe(true);
    fireEvent.change(screen.getByLabelText("To"), { target: { value: "cc-y" } });
    fireEvent.change(screen.getByLabelText("Message"), { target: { value: "Please stop at the tests." } });
    fireEvent.click(send);
    await waitFor(() => expect(calls).toContainEqual(["/api/phei/conversation", { session: "cc-y", text: "Please stop at the tests." }, undefined]));
    await waitFor(() => expect(screen.getByLabelText("Message").value).toBe(""));
  });

  it("matches a standing team's agents even after their sessions ended", () => {
    expect(teamMatch(shop, { fromSession: "cc-old", fromAgent: "claude-3", toSession: "cc-z", toAgent: "claude-9" })).toBe(true);
    expect(teamMatch(shop, { fromSession: "cc-x", fromAgent: "claude-1", toSession: "cc-y", toAgent: "claude-4" })).toBe(false);
    expect(teamMatch(undefined, {})).toBe(true);
  });
});
