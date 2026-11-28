import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, fireEvent, cleanup, waitFor } from "@testing-library/react";

// "New session" sends the form's action for the broker's new-session surface.

const calls = [];
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path, body) => {
    calls.push({ path, body });
    if (path === "/api/new-session") {
      return { agents: ["claude-1"], a2ui: [{
        version: "1.0",
        createSurface: { surfaceId: "new-session", catalogId: "https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json",
          dataModel: { agent: ["claude-1"] }, components: [
            { id: "start_label", component: "Text", text: "Start" },
            { id: "start", component: "Button", child: "start_label", action: { event: { name: "start", context: { agent: { path: "/agent" } } } } },
            { id: "buttons", component: "Row", children: ["start"] },
            { id: "root", component: "Card", child: "buttons" },
          ] },
      }] };
    }
    return { agent: "claude-1" };
  }),
}));

const { NewSessionPanel } = await import("@/pages/Panels");

afterEach(() => { cleanup(); calls.length = 0; });

describe("NewSessionPanel", () => {
  it("starts the session through the new-session surface", async () => {
    const onClose = vi.fn(), onStarted = vi.fn();
    render(<NewSessionPanel agent="claude-1" onClose={onClose} onStarted={onStarted} onSignedOut={() => {}} />);
    fireEvent.click(await screen.findByRole("button", { name: "Start" }));
    await waitFor(() => expect(onClose).toHaveBeenCalled());
    // The page reloads what the agents do, so the new session shows at once.
    expect(onStarted).toHaveBeenCalled();
    const sent = calls.find((c) => c.path === "/api/action");
    expect(sent.body.action.surfaceId).toBe("new-session");
    expect(sent.body.action.name).toBe("start");
    expect(screen.queryByText(/Could not start the session/)).toBeNull();
  });
});
