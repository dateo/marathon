import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, fireEvent, act } from "@testing-library/react";

let entries = [];
const sends = [];
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path, body) => {
    if (path === "/api/chat/send") { sends.push(body); if (body.text === "fail") throw new Error("The agent did not answer."); return { how: "typed" }; }
    if (path.startsWith("/api/chat?")) return { cursor: 10, size: 10, more: false, reset: true, entries };
    return {};
  }),
}));
const { ChatPage, unseen } = await import("@/pages/Chat");

// A message you send shows at once and stays, marked as waiting, until the
// transcript has it (Claude Code queues what you type while it works).

afterEach(() => { cleanup(); entries = []; sends.length = 0; });
const SID = "0b9c1f6e-1111-4222-8333-444455556666";
const busy = { agents: [{ agent: "claude-2", features: ["interrupt"], sessions: [{ sessionId: SID, status: "busy", pane: "%1", window: "code:2" }] }] };

describe("unseen", () => {
  it("drops a sent message once the transcript has it, by text and time", () => {
    const at = Date.parse("2026-12-03T10:00:00Z");
    const sent = [{ id: "1", text: "check  the linter\n", at }, { id: "2", text: "and the docs", at }];
    expect(unseen(sent, [{ kind: "user", text: "check the linter", ts: "2026-12-03T10:00:30Z" }]).map((m) => m.id)).toEqual(["2"]);
    // The same text from long before does not count.
    expect(unseen(sent, [{ kind: "user", text: "and the docs", ts: "2026-12-03T09:00:00Z" }])).toHaveLength(2);
  });
});

describe("ChatPage sending", () => {
  it("shows your message at once, queued while the agent works, until the transcript has it", async () => {
    entries = [{ id: "u1", kind: "user", ts: new Date().toISOString(), text: "Fix the tests" }];
    busy.agents[0].sessions[0].title = "Tests";
    const { rerender } = render(<ChatPage agent="claude-2" session={SID} activity={busy} inbox={[]} onSignedOut={() => {}} />);
    await screen.findByText("Fix the tests", { selector: "[data-anchor] div" });
    fireEvent.change(screen.getByLabelText("Message to the agent"), { target: { value: "also check the linter" } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    expect(screen.getByLabelText("Your message, not read yet").textContent).toContain("also check the linter");
    expect(await screen.findByText("Queued: the agent reads it after its current step.")).toBeTruthy();
    expect(sends).toEqual([{ agent: "claude-2", session: SID, text: "also check the linter" }]);

    // Claude reads it mid-turn: the relay reports it as your message, the waiting copy goes.
    entries = [...entries, { id: "q1", kind: "user", ts: new Date().toISOString(), text: "also check the linter", midTurn: true }];
    await act(async () => { await new Promise((r) => setTimeout(r, 1300)); });
    rerender(<ChatPage agent="claude-2" session={SID} activity={busy} inbox={[]} onSignedOut={() => {}} />);
    expect(screen.queryByText(/Queued:/)).toBeNull();
    expect(screen.queryByLabelText("Your message, not read yet")).toBeNull();
    expect(screen.getAllByText("also check the linter", { selector: "[data-anchor] div" })).toHaveLength(1);
    expect(screen.getByText("Read while the agent worked")).toBeTruthy();
  });

  it("takes the waiting copy back when sending fails, and keeps the text", async () => {
    render(<ChatPage agent="claude-2" session={SID} activity={busy} inbox={[]} onSignedOut={() => {}} />);
    const box = screen.getByLabelText("Message to the agent");
    fireEvent.change(box, { target: { value: "fail" } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.queryByLabelText("Your message, not read yet")).toBeNull();
    expect(box.value).toBe("fail");
  });
});

describe("took", () => {
  it("says how long Claude worked on an answer", async () => {
    const { took } = await import("@/pages/Chat");
    expect(took({ start: "2026-12-03T10:00:00Z", end: "2026-12-03T10:00:42Z" })).toBe("42 s");
    expect(took({ start: "2026-12-03T10:00:00Z", end: "2026-12-03T10:07:20Z" })).toBe("7 min");
    expect(took({ start: "2026-12-03T10:00:00Z", end: "2026-12-03T10:00:00Z" })).toBe("");
  });
});
