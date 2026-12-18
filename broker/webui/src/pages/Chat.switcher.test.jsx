import { describe, it, expect, afterEach, beforeEach } from "vitest";
import { render, screen, cleanup, fireEvent, act } from "@testing-library/react";
import { AppSwitcher, ChatRail, openTarget } from "@/components/appswitcher";
import { termLink } from "@/lib/format";
import { setAgentLooks } from "@/lib/agentlooks";

// The main app: a rail beside the chat view, and the switch keys on every page.

const activity = { agents: [
  { agent: "claude-1", sessions: [{ sessionId: "a1", pane: "%4", title: "Fix the login", status: "idle", since: 1 },
    { sessionId: "a2", pane: "", title: "Outside tmux", status: "idle", since: 2 }] },
  { agent: "claude-2", sessions: [{ sessionId: "b1", pane: "%2", title: "Import gaps", status: "idle", since: 1 }] },
] };

beforeEach(() => { location.hash = "#/agents"; });
afterEach(() => { cleanup(); localStorage.clear(); });
// jsdom has no modal dialogs, ResizeObserver or scrollIntoView (the finder's cmdk uses both).
HTMLDialogElement.prototype.showModal ||= function showModal() { this.open = true; };
HTMLDialogElement.prototype.close ||= function close() { this.open = false; };
globalThis.ResizeObserver ||= class { observe() {} unobserve() {} disconnect() {} };
Element.prototype.scrollIntoView ||= function scrollIntoView() {};

describe("ChatRail", () => {
  it("the chat view shows the rail with the current session marked", () => {
    const { container } = render(<ChatRail activity={activity} agent="claude-2" session="b1" />);
    expect(container.querySelector('[data-session="claude-2/b1"]').getAttribute("aria-current")).toBe("true");
  });
  it("picking a session navigates to its chat, keeping where the conversation was opened from", () => {
    location.hash = "#/chat/claude-2/b1?from=%23%2Finbox";
    const { container } = render(<ChatRail activity={activity} agent="claude-2" session="b1" />);
    fireEvent.click(container.querySelector('[data-session="claude-1/a1"]'));
    expect(location.hash).toBe("#/chat/claude-1/a1?from=%23%2Finbox");
  });
  it("a rail entry's terminal button links to the terminal page for its pane", () => {
    location.hash = "#/chat/claude-2/b1";
    render(<ChatRail activity={activity} agent="claude-2" session="b1" />);
    fireEvent.click(screen.getByRole("button", { name: "Expand sessions" }));
    const link = screen.getByRole("link", { name: "Fix the login in the terminal" });
    expect(link.getAttribute("href")).toBe(termLink("claude-1", "%4", "/#/chat/claude-2/b1"));
  });
});

describe("openTarget", () => {
  it("from the chat view: the chat; elsewhere: the terminal if there is a pane, else the chat", () => {
    const withPane = { agent: "claude-1", sessionId: "a1", pane: "%4" };
    const noPane = { agent: "claude-1", sessionId: "a2", pane: "" };
    expect(openTarget(withPane, "chat", "#/chat/claude-2/b1")).toEqual({ hash: "#/chat/claude-1/a1" });
    expect(openTarget(withPane, "inbox", "#/inbox")).toEqual({ href: termLink("claude-1", "%4", "/#/inbox") });
    expect(openTarget(noPane, "inbox", "#/inbox")).toEqual({ hash: "#/chat/claude-1/a2?from=%23%2Finbox" });
    // Switching between conversations keeps where the first one was opened from.
    expect(openTarget(withPane, "chat", "#/chat/claude-2/b1?from=%23%2Fagents")).toEqual({ hash: "#/chat/claude-1/a1?from=%23%2Fagents" });
  });
  it("a local-model agent's session always opens as its conversation (no terminal)", () => {
    setAgentLooks([{ agent: "claude-local-1", local: true }]);
    try {
      expect(openTarget({ agent: "claude-local-1", sessionId: "l1", pane: "%1" }, "inbox", "#/inbox")).toEqual({ hash: "#/chat/claude-local-1/l1?from=%23%2Finbox" });
    } finally { setAgentLooks([]); }
  });
});

describe("AppSwitcher", () => {
  it("Alt+K on window opens the search on any page", () => {
    render(<AppSwitcher activity={activity} page="usage" chat={null} />);
    act(() => { fireEvent.keyDown(window, { code: "KeyK", key: "k", altKey: true }); });
    expect(screen.getByRole("combobox", { name: "Find a session" })).toBeTruthy();
  });
  it("keys without Alt are left to the page", () => {
    render(<AppSwitcher activity={activity} page="inbox" chat={null} />);
    const e = new KeyboardEvent("keydown", { code: "KeyN", key: "n", cancelable: true });
    act(() => { window.dispatchEvent(e); });
    expect(e.defaultPrevented).toBe(false);
    expect(screen.queryByRole("combobox", { name: "Find a session" })).toBeNull();
  });
});
