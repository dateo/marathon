import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, fireEvent, cleanup, act } from "@testing-library/react";
import { SessionRail, Switcher } from "@/components/switcher";

afterEach(() => { cleanup(); localStorage.clear(); });

const S = (agent, id, title, extra = {}) => ({ agent, sessionId: id, pane: `%${id.length}`, title, status: "idle", waiting: "", since: 0, key: `${agent}/${id}`, ...extra });
const sessions = [
  S("claude-1", "a1", "Spec freeze"),
  S("claude-1", "a2", "Fix the login", { waiting: "permission" }),
  S("claude-2", "b1", "Import gaps"),
];

describe("SessionRail", () => {
  it("collapsed rail shows one dot per session, waiting marked", () => {
    const { container } = render(<SessionRail sessions={sessions} current="claude-1/a1" onPick={() => {}} onAgent={() => {}} />);
    const dots = container.querySelectorAll("[data-session]");
    expect(dots).toHaveLength(3);
    expect(container.querySelector('[data-session="claude-1/a2"]').dataset.status).toBe("waiting");
    expect(screen.queryByText("Spec freeze")).toBeNull(); // collapsed: no titles
  });
  it("current session is marked", () => {
    const { container } = render(<SessionRail sessions={sessions} current="claude-2/b1" onPick={() => {}} onAgent={() => {}} />);
    expect(container.querySelector('[data-session="claude-2/b1"]').getAttribute("aria-current")).toBe("true");
  });
  it("clicking the strip expands and lists titles; Escape collapses", () => {
    render(<SessionRail sessions={sessions} current="" onPick={() => {}} onAgent={() => {}} />);
    fireEvent.click(screen.getByRole("button", { name: "Expand sessions" }));
    expect(screen.getByText("Spec freeze")).toBeTruthy();
    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByText("Spec freeze")).toBeNull();
  });
  it("clicking a session calls onPick with it", () => {
    const onPick = vi.fn();
    const { container } = render(<SessionRail sessions={sessions} current="" onPick={onPick} onAgent={() => {}} />);
    fireEvent.click(container.querySelector('[data-session="claude-2/b1"]'));
    expect(onPick).toHaveBeenCalledWith(sessions[2]);
  });
  it("the agent button calls onAgent with the agent", () => {
    const onAgent = vi.fn();
    render(<SessionRail sessions={sessions} current="" onPick={() => {}} onAgent={onAgent} />);
    fireEvent.click(screen.getByRole("button", { name: "Open claude-2's tmux" }));
    expect(onAgent).toHaveBeenCalledWith("claude-2");
  });
  it("renders with a current key that is not in the list", () => {
    const { container } = render(<SessionRail sessions={sessions} current="claude-9/gone" onPick={() => {}} onAgent={() => {}} />);
    expect(container.querySelectorAll('[aria-current="true"]')).toHaveLength(0);
  });
});

const key = (code, extra = {}) => ({ type: "keydown", code, key: code, altKey: true, shiftKey: false, ...extra });

describe("Switcher", () => {
  it("Alt+K opens the search, typing filters by title/agent, Enter picks", () => {
    const onPick = vi.fn(), keyTarget = { current: null };
    render(<Switcher sessions={sessions} current="claude-1/a1" onPick={onPick} keyTarget={keyTarget} />);
    act(() => { expect(keyTarget.current(key("KeyK", { key: "k" }))).toBe(true); });
    const input = screen.getByRole("searchbox", { name: "Find a session" });
    fireEvent.change(input, { target: { value: "login" } });
    expect(screen.queryByText("Import gaps")).toBeNull();
    fireEvent.keyDown(input, { key: "Enter" });
    expect(onPick).toHaveBeenCalledWith(sessions[1]);
  });
  it("Alt+` twice then Alt keyup picks the third MRU entry", () => {
    localStorage.setItem("stack.mru", JSON.stringify(["claude-1/a1", "claude-2/b1", "claude-1/a2"]));
    const onPick = vi.fn(), keyTarget = { current: null };
    render(<Switcher sessions={sessions} current="claude-1/a1" onPick={onPick} keyTarget={keyTarget} />);
    act(() => { keyTarget.current(key("Backquote")); });
    expect(screen.getByRole("listbox", { name: "Recent sessions" })).toBeTruthy();
    act(() => { keyTarget.current(key("Backquote")); });
    act(() => { keyTarget.current({ type: "keyup", code: "AltLeft", key: "Alt", altKey: false }); });
    expect(onPick).toHaveBeenCalledWith(sessions[1]);
    expect(screen.queryByRole("listbox", { name: "Recent sessions" })).toBeNull();
  });
  it("with no current session Alt+` and release picks the most recent one", () => {
    localStorage.setItem("stack.mru", JSON.stringify(["claude-2/b1", "claude-1/a1"]));
    const onPick = vi.fn(), keyTarget = { current: null };
    render(<Switcher sessions={sessions} current="" onPick={onPick} keyTarget={keyTarget} />);
    act(() => { keyTarget.current(key("Backquote")); });
    act(() => { keyTarget.current({ type: "keyup", code: "AltLeft", key: "Alt", altKey: false }); });
    expect(onPick).toHaveBeenCalledWith(sessions[2]);
  });

  it("Alt+ArrowDown picks the next session in rail order, wrapping", () => {
    const onPick = vi.fn(), keyTarget = { current: null };
    render(<Switcher sessions={sessions} current="claude-2/b1" onPick={onPick} keyTarget={keyTarget} />);
    act(() => { keyTarget.current(key("ArrowDown")); });
    expect(onPick).toHaveBeenCalledWith(sessions[0]);
  });
});
