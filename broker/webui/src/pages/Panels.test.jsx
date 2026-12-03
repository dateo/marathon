import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, fireEvent, cleanup, waitFor } from "@testing-library/react";

// "New session" sends the form's action for the broker's new-session surface.

const calls = [];
let startedTeam = "";
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path, body) => {
    calls.push({ path, body });
    if (path.startsWith("/api/new-session")) {
      return { agents: ["claude-1"], a2ui: [{
        version: "1.0",
        createSurface: { surfaceId: "new-session", catalogId: "https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json",
          dataModel: { agent: ["claude-1"] }, components: [
            { id: "start_label", component: "Text", text: "Start" },
            { id: "start", component: "Button", child: "start_label", action: { event: { name: "start", context: { agent: { "@path": "/agent" } } } } },
            { id: "agent", component: "ChoicePicker", label: "Agent", variant: "mutuallyExclusive",
              options: [{ label: "claude-1", value: "claude-1" }, { label: "claude-2", value: "claude-2" }], value: { "@path": "/agent" } },
            { id: "buttons", component: "Row", children: ["start"] },
            { id: "col", component: "Column", children: ["agent", "buttons"] },
            { id: "root", component: "Card", child: "col" },
          ] },
      }] };
    }
    return { agent: "claude-1", pane: "%7", team: startedTeam };
  }),
}));

const { NewSessionPanel } = await import("@/pages/Panels");

afterEach(() => { cleanup(); calls.length = 0; startedTeam = ""; });

describe("NewSessionPanel", () => {
  it("starts the session through the new-session surface", async () => {
    const onClose = vi.fn(), onStarted = vi.fn();
    render(<NewSessionPanel agent="claude-1" onClose={onClose} onStarted={onStarted} onSignedOut={() => {}} />);
    fireEvent.click(await screen.findByRole("button", { name: "Start" }));
    await waitFor(() => expect(onClose).toHaveBeenCalled());
    // The page reloads what the agents do, and opens the new session's terminal.
    expect(onStarted).toHaveBeenCalledWith({ agent: "claude-1", pane: "%7", team: "" });
    const sent = calls.find((c) => c.path === "/api/action");
    expect(sent.body.action.surfaceId).toBe("new-session");
    expect(sent.body.action.name).toBe("start");
    expect(screen.queryByText(/Could not start the session/)).toBeNull();
  });
  it("asks for the form of its agent and reloads it when the agent changes", async () => {
    render(<NewSessionPanel agent="claude-1" onClose={() => {}} onSignedOut={() => {}} />);
    await screen.findByRole("button", { name: "Start" });
    expect(calls.map((c) => c.path)).toContain("/api/new-session?agent=claude-1");
    fireEvent.click(screen.getByRole("radio", { name: "claude-2" }));
    await waitFor(() => expect(calls.map((c) => c.path)).toContain("/api/new-session?agent=claude-2"));
  });
  it("asks for the form with the team chosen on the Teams page, and says a team session runs on its own", async () => {
    startedTeam = "t_0123456789abcdef";
    const onStarted = vi.fn();
    render(<NewSessionPanel agent="claude-1" team="t_0123456789abcdef" onClose={() => {}} onStarted={onStarted} onSignedOut={() => {}} />);
    fireEvent.click(await screen.findByRole("button", { name: "Start" }));
    expect(calls.map((c) => c.path)).toContain("/api/new-session?agent=claude-1&team=t_0123456789abcdef");
    // The page then stays where it is: no terminal to attach to.
    await waitFor(() => expect(onStarted).toHaveBeenCalledWith({ agent: "claude-1", pane: "%7", team: "t_0123456789abcdef" }));
  });
});
