import { describe, it, expect, afterEach, beforeEach, vi } from "vitest";
import { render, screen, cleanup, act, fireEvent } from "@testing-library/react";

// The terminal with the session switcher: keys before xterm, switching in
// place, and the current session from tmux's title (stack-pane:%N).

const fake = vi.hoisted(() => ({ terms: [], sockets: [], log: [] }));
vi.mock("@xterm/xterm", () => ({
  Terminal: class {
    constructor() { this.cols = 80; this.rows = 24; fake.terms.push(this); }
    loadAddon() {} open() {} focus() {} write() {} dispose() {}
    onData() { return { dispose() {} }; }
    onResize() { return { dispose() {} }; }
    attachCustomKeyEventHandler(fn) { this.keyFn = fn; }
    onTitleChange(fn) { this.titleFn = fn; return { dispose() {} }; }
  },
}));
vi.mock("@xterm/addon-fit", () => ({ FitAddon: class { fit() {} } }));
vi.mock("@xterm/xterm/css/xterm.css", () => ({}));
let activity;
vi.mock("@/lib/api", () => ({ SignedOut: class extends Error {}, api: vi.fn(async () => activity) }));

const { TerminalPage, TerminalWithSwitcher } = await import("@/pages/Terminal");
const last = () => fake.terms[fake.terms.length - 1];

beforeEach(() => {
  fake.terms.length = 0; fake.sockets.length = 0; fake.log.length = 0;
  globalThis.ResizeObserver = class { observe() {} disconnect() {} };
  globalThis.WebSocket = class {
    static OPEN = 1;
    constructor(url) { this.url = url; this.readyState = 0; fake.sockets.push(this); fake.log.push(`open ${url}`); }
    send() {}
    close() { this.readyState = 3; fake.log.push(`close ${this.url}`); }
  };
  activity = { agents: [
    { agent: "claude-1", sessions: [{ sessionId: "a1", pane: "%4", title: "Fix the login", status: "idle", since: 1 },
      { sessionId: "a2", pane: "%7", title: "Spec freeze", status: "busy", since: 2 }] },
    { agent: "claude-2", sessions: [{ sessionId: "b1", pane: "%2", title: "Import gaps", status: "idle", since: 1 }] },
  ] };
  location.hash = "#agent=claude-1&pane=%254&back=%2F%23%2Fagents";
});
afterEach(cleanup);

describe("TerminalPage", () => {
  it("matched switch keys are not forwarded", () => {
    render(<TerminalPage agent="claude-1" pane="%4" back="/#/agents" keyHandler={(e) => e.altKey && e.code === "Backquote"} standalone />);
    expect(last().keyFn({ type: "keydown", altKey: true, code: "Backquote", key: "`" })).toBe(false);
    expect(last().keyFn({ type: "keydown", altKey: true, code: "KeyB", key: "b" })).toBe(true);
  });

  it("a switch shows Connecting, never the old socket's Ended", () => {
    const { rerender } = render(<TerminalPage agent="claude-1" pane="%4" back="/#/agents" standalone />);
    const old = fake.sockets[0];
    act(() => { old.onopen?.(); });
    rerender(<TerminalPage agent="claude-2" pane="%2" back="/#/agents" standalone />);
    act(() => { old.onclose?.({ code: 1006, reason: "" }); old.onmessage?.({ data: new ArrayBuffer(1) }); });
    expect(screen.getByText("Connecting")).toBeTruthy();
    expect(screen.queryByText("Ended")).toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("a new agent/pane closes the old socket before opening the new one", () => {
    const { rerender } = render(<TerminalPage agent="claude-1" pane="%4" back="/#/agents" standalone />);
    rerender(<TerminalPage agent="claude-2" pane="%2" back="/#/agents" standalone />);
    rerender(<TerminalPage agent="claude-1" pane="%7" back="/#/agents" standalone />);
    expect(fake.sockets.filter((s) => s.readyState !== 3)).toHaveLength(1);
    const opens = fake.log.map((l, i) => [l, i]).filter(([l]) => l.startsWith("open")).map(([, i]) => i);
    const closes = fake.log.map((l, i) => [l, i]).filter(([l]) => l.startsWith("close")).map(([, i]) => i);
    expect(closes[0]).toBeLessThan(opens[1]);
    expect(closes[1]).toBeLessThan(opens[2]);
  });
});

describe("TerminalWithSwitcher", () => {
  it("the terminal gets its own width beside the rail, no padding xterm would miscount", async () => {
    const { container } = render(<TerminalWithSwitcher />);
    await screen.findByText("Fix the login", { selector: "[data-session-title]" });
    const box = container.querySelector('[aria-label="Terminal of claude-1"]');
    expect(box.className).not.toMatch(/\bpl-/);
    expect(box.previousElementSibling?.dataset.railSpace).toBe("");
  });

  it("the header shows the session title for the current pane", async () => {
    render(<TerminalWithSwitcher />);
    expect(await screen.findByText("Fix the login", { selector: "[data-session-title]" })).toBeTruthy();
  });

  it("a stack-pane title from tmux makes that pane's session current", async () => {
    const { container } = render(<TerminalWithSwitcher />);
    await screen.findByText("Fix the login", { selector: "[data-session-title]" });
    act(() => { last().titleFn("stack-pane:%7"); });
    expect(screen.getByText("Spec freeze", { selector: "[data-session-title]" })).toBeTruthy();
    expect(container.querySelector('[data-session="claude-1/a2"]').getAttribute("aria-current")).toBe("true");
  });

  it("picking the hash's own pane after moving in tmux reconnects to it", async () => {
    const { container } = render(<TerminalWithSwitcher />);
    await screen.findByText("Fix the login", { selector: "[data-session-title]" });
    act(() => { last().titleFn("stack-pane:%7"); });
    const before = fake.sockets.length;
    act(() => { fireEvent.click(container.querySelector('[data-session="claude-1/a1"]')); });
    expect(fake.sockets.length).toBe(before + 1);
  });

  it("a pick switches in place: the hash names the session's agent and pane", async () => {
    const { container } = render(<TerminalWithSwitcher />);
    await screen.findByText("Fix the login", { selector: "[data-session-title]" });
    act(() => { fireEvent.click(container.querySelector('[data-session="claude-2/b1"]')); });
    const p = new URLSearchParams(location.hash.slice(1));
    expect([p.get("agent"), p.get("pane"), p.get("back")]).toEqual(["claude-2", "%2", "/#/agents"]);
  });
});
