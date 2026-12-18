import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, within } from "@testing-library/react";

// The inbox flyout always has Conversation and Terminal in its footer, and every
// flyout pushes the page aside instead of covering it.

vi.mock("@/lib/api", () => ({ SignedOut: class extends Error {}, api: vi.fn(async () => ({})) }));
const { ItemPanel } = await import("@/pages/Panels");
const { setAgentLooks } = await import("@/lib/agentlooks");

afterEach(() => { cleanup(); setAgentLooks([]); });

const surface = (id) => [{ version: "1.0", createSurface: { surfaceId: id, catalogId: "https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json",
  dataModel: {}, components: [
    { id: "t", component: "Text", text: "Claude finished." },
    { id: "root", component: "Card", child: "t" },
  ] } }];
const item = (over) => ({ id: "x1", kind: "idle", agent: "claude-2", sessionId: "aaaaaaaa-0000-4000-8000-000000000001", pane: "%3",
  created: "2026-12-03T09:00:00Z", summary: "Done", a2ui: surface("x1"), ...over });
const footer = () => screen.getByRole("link", { name: /Conversation/ }).closest("aside > div:last-child");
const show = (it) => render(<ItemPanel item={it} onClose={() => {}} onDone={() => {}} onReplied={() => {}} onSignedOut={() => {}} />);

describe("ItemPanel footer", () => {
  it("links the session's conversation and its terminal, even without answer buttons", () => {
    show(item());
    const f = within(footer());
    expect(f.getByRole("link", { name: /Conversation/ }).getAttribute("href")).toMatch(/^#\/chat\/claude-2\/aaaaaaaa-0000-4000-8000-000000000001/);
    expect(f.getByRole("link", { name: /Terminal/ }).getAttribute("href")).toBe("#/terminal/claude-2?pane=%253&back=%23%2Finbox%2Fr%2Fx1");
  });

  it("keeps both buttons, switched off with the reason shown under them, when they cannot work", () => {
    setAgentLooks([{ agent: "claude-local-1", local: true }]);
    show(item({ agent: "claude-local-1", sessionId: "" }));
    const chat = screen.getByRole("button", { name: /Conversation/ });
    expect(chat.disabled).toBe(true);
    const term = screen.getByRole("button", { name: /Terminal/ });
    expect(term.disabled).toBe(true);
    expect(term.title).toBe(""); // a tooltip cannot show on a disabled button, nor on a phone
    // The reasons are text on the page, and the buttons are described by them.
    const why = screen.getByText(/A local-model agent has no terminal\./);
    expect(why.textContent).toContain("The conversation opens once the session has reported its id.");
    expect(document.getElementById(term.getAttribute("aria-describedby"))).toBe(why);
    expect(document.getElementById(chat.getAttribute("aria-describedby"))).toBe(why);
  });

  it("pushes the page aside while it is open", () => {
    const { unmount } = show(item());
    expect(document.documentElement.dataset.sidePanel).toBe("1");
    unmount();
    expect(document.documentElement.dataset.sidePanel).toBeUndefined();
  });

  it("shows the request's facts and session links when it has no form, never a blank panel", () => {
    show(item({ a2ui: undefined, sessionTitle: "Checkout payment retries" }));
    expect(screen.getByRole("heading", { name: "Done" })).toBeTruthy();
    expect(screen.getByText("Checkout payment retries")).toBeTruthy();
    expect(screen.getByText("No form for this request here.")).toBeTruthy();
    expect(within(footer()).getByRole("link", { name: /Conversation/ })).toBeTruthy();
  });
});
