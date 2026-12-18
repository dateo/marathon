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
      const agent = new URLSearchParams(path.split("?")[1]).get("agent") || "claude-1";
      return { agents: ["claude-1", "claude-2"], agent, a2ui: form(agent) };
    }
    return { agent: "claude-1", pane: "%7", team: startedTeam };
  }),
}));

// The broker's form, as for the web UI (layout=tabs): claude-2 has an earlier
// session to continue and offers fewer models.
const bind = (p) => ({ "@path": p });
function form(agent) {
  const models = agent === "claude-1" ? ["", "opus", "haiku"] : ["", "opus"];
  return [{ version: "1.0", createSurface: { surfaceId: "new-session", catalogId: "https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json",
    dataModel: { agent: [agent], folder: "", prompt: "", model: [""], resume: ["claude-2/s1"] }, components: [
      { id: "start_label", component: "Text", text: "Start" },
      { id: "start", component: "Button", variant: "primary", child: "start_label",
        action: { event: { name: "new_session.start", context: { agent: bind("/agent"), folder: bind("/folder"), prompt: bind("/prompt"), model: bind("/model"), mode: "new" } } } },
      { id: "cont_label", component: "Text", text: "Continue session" },
      { id: "continue", component: "Button", variant: "primary", child: "cont_label",
        action: { event: { name: "new_session.start", context: { agent: bind("/agent"), resume: bind("/resume"), mode: "resume" } } } },
      { id: "agent", component: "ChoicePicker", label: "Agent", variant: "mutuallyExclusive",
        options: [{ label: "claude-1", value: "claude-1" }, { label: "claude-2", value: "claude-2" }], value: bind("/agent") },
      { id: "folder", component: "TextField", label: "Or another folder", value: bind("/folder") },
      { id: "start_row", component: "Row", children: ["start"] },
      { id: "resume", component: "ChoicePicker", label: "Earlier session", filterable: true, variant: "mutuallyExclusive",
        options: [{ label: "Fix the login · app · 1 h ago", value: "claude-2/s1" }, { label: "Docs · site · 2 h ago", value: "claude-2/s2" }], value: bind("/resume") },
      { id: "continue_row", component: "Row", children: ["continue"] },
      { id: "new_tab", component: "Column", children: ["folder", "start_row"] },
      { id: "continue_tab", component: "Column", children: ["resume", "continue_row"] },
      { id: "where", component: "Tabs", tabs: [{ title: "New session", child: "new_tab" }, { title: "Continue earlier", child: "continue_tab" }] },
      { id: "prompt", component: "TextField", label: "First prompt (optional)", variant: "longText", value: bind("/prompt") },
      { id: "model", component: "ChoicePicker", label: "Model", variant: "mutuallyExclusive", displayStyle: "chips",
        options: models.map((m) => ({ label: m || "Default", value: m })), value: bind("/model") },
      { id: "col", component: "Column", children: ["agent", "where", "prompt", "model"] },
      { id: "root", component: "Card", child: "col" },
    ] } }];
}

const { NewSessionPanel, carryOver } = await import("@/pages/Panels");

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
    expect(sent.body.action.name).toBe("new_session.start");
    expect(sent.body.action.context.mode).toBe("new");
    expect(screen.queryByText(/Could not start the session/)).toBeNull();
  });
  it("asks for the form of its agent and reloads it when the agent changes", async () => {
    render(<NewSessionPanel agent="claude-1" onClose={() => {}} onSignedOut={() => {}} />);
    await screen.findByRole("button", { name: "Start" });
    expect(calls.map((c) => c.path)).toContain("/api/new-session?layout=tabs&agent=claude-1");
    fireEvent.click(screen.getByRole("radio", { name: "claude-2" }));
    await waitFor(() => expect(calls.map((c) => c.path)).toContain("/api/new-session?layout=tabs&agent=claude-2&teamFrom=claude-1"));
  });
  it("keeps what was typed and chosen when the agent changes", async () => {
    render(<NewSessionPanel agent="claude-1" onClose={() => {}} onSignedOut={() => {}} />);
    fireEvent.change(await screen.findByLabelText("First prompt (optional)"), { target: { value: "Review MR 12" } });
    fireEvent.change(screen.getByLabelText("Or another folder"), { target: { value: "/w/shop" } });
    fireEvent.click(screen.getByRole("radio", { name: "opus" }));
    fireEvent.click(screen.getByRole("radio", { name: "claude-2" }));
    await waitFor(() => expect(calls.map((c) => c.path).filter((p) => p.includes("claude-2"))).toHaveLength(1));
    await waitFor(() => expect(screen.getByLabelText("First prompt (optional)").value).toBe("Review MR 12"));
    expect(screen.getByLabelText("Or another folder").value).toBe("/w/shop");
    expect(screen.getByRole("radio", { name: "opus" }).getAttribute("aria-checked")).toBe("true");
    expect(screen.getByRole("radio", { name: "claude-2" }).getAttribute("aria-checked")).toBe("true");
    fireEvent.click(screen.getByRole("radio", { name: "opus" })); // again: back to Default
    expect(screen.getByRole("radio", { name: "Default" }).getAttribute("aria-checked")).toBe("true");
  });
  it("continues an earlier session from its tab, with the tab's own button", async () => {
    render(<NewSessionPanel agent="claude-1" onClose={() => {}} onSignedOut={() => {}} />);
    fireEvent.mouseDown(await screen.findByRole("tab", { name: "Continue earlier" }));
    expect(screen.queryByRole("button", { name: "Start" })).toBeNull();
    fireEvent.change(screen.getByRole("searchbox", { name: "Search: Earlier session" }), { target: { value: "docs" } });
    expect(screen.queryByRole("radio", { name: /Fix the login/ })).toBeTruthy(); // the chosen one stays
    fireEvent.click(screen.getByRole("radio", { name: /Docs/ }));
    fireEvent.change(screen.getByRole("searchbox"), { target: { value: "nothing like it" } });
    fireEvent.click(screen.getByRole("button", { name: "Continue session" }));
    await waitFor(() => expect(calls.find((c) => c.path === "/api/action")).toBeTruthy());
    const ctx = calls.find((c) => c.path === "/api/action").body.action.context;
    expect(ctx).toMatchObject({ mode: "resume", resume: ["claude-2/s2"] });
  });
  it("asks for the form with the team chosen on the Teams page, and says a team session runs on its own", async () => {
    startedTeam = "t_0123456789abcdef";
    const onStarted = vi.fn();
    render(<NewSessionPanel agent="claude-1" team="t_0123456789abcdef" onClose={() => {}} onStarted={onStarted} onSignedOut={() => {}} />);
    fireEvent.click(await screen.findByRole("button", { name: "Start" }));
    expect(calls.map((c) => c.path)).toContain("/api/new-session?layout=tabs&agent=claude-1&team=t_0123456789abcdef");
    // The page then stays where it is: no terminal to attach to.
    await waitFor(() => expect(onStarted).toHaveBeenCalledWith({ agent: "claude-1", pane: "%7", team: "t_0123456789abcdef" }));
  });
});

describe("carryOver", () => {
  it("takes text over, and choices only where the next form offers them", () => {
    const next = form("claude-2");
    carryOver(next, { agent: ["claude-1"], prompt: "Go", folder: "/w", model: ["haiku"], resume: ["claude-1/x"], unknown: "x" });
    const data = next[0].createSurface.dataModel;
    expect(data).toMatchObject({ agent: ["claude-2"], prompt: "Go", folder: "/w", model: [""], resume: ["claude-2/s1"] });
    expect("unknown" in data).toBe(false);
    const again = form("claude-2");
    carryOver(again, { model: ["opus"] });
    expect(again[0].createSurface.dataModel.model).toEqual(["opus"]);
  });
});
