import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, fireEvent, cleanup, act } from "@testing-library/react";
import { SessionRail, Switcher } from "@/components/switcher";

afterEach(() => { cleanup(); localStorage.clear(); });
// jsdom has no modal dialogs, ResizeObserver or scrollIntoView (cmdk uses both).
HTMLDialogElement.prototype.showModal ||= function showModal() { this.open = true; };
HTMLDialogElement.prototype.close ||= function close() { this.open = false; };
globalThis.ResizeObserver ||= class { observe() {} unobserve() {} disconnect() {} };
Element.prototype.scrollIntoView ||= function scrollIntoView() {};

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
  it("the expanded rail shows each session's current step; collapsed, the dot names it", () => {
    const withStep = [S("claude-1", "a1", "Spec freeze", { step: "Running tests" })];
    const { container } = render(<SessionRail sessions={withStep} current="" onPick={() => {}} onAgent={() => {}} />);
    const dot = container.querySelector('[data-session="claude-1/a1"]');
    expect(dot.getAttribute("title")).toBeNull();
    expect(dot.getAttribute("aria-label")).toContain("Running tests");
    fireEvent.click(screen.getByRole("button", { name: "Expand sessions" }));
    expect(screen.getByText("Running tests")).toBeTruthy();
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
  it("a mouse resting on the rail opens it; a finger does not (it taps »)", () => {
    vi.useFakeTimers();
    try {
      render(<SessionRail sessions={sessions} current="" onPick={() => {}} onAgent={() => {}} />);
      const rail = screen.getByRole("navigation", { name: "Sessions" });
      fireEvent.pointerEnter(rail, { pointerType: "touch" });
      act(() => vi.advanceTimersByTime(400));
      expect(screen.queryByText("Spec freeze")).toBeNull();
      fireEvent.pointerEnter(rail, { pointerType: "mouse" });
      act(() => vi.advanceTimersByTime(400));
      expect(screen.getByText("Spec freeze")).toBeTruthy();
      fireEvent.pointerLeave(rail, { pointerType: "mouse" });
      expect(screen.queryByText("Spec freeze")).toBeNull();
    } finally {
      vi.useRealTimers();
    }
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
    fireEvent.click(screen.getByRole("button", { name: "Open claude-2's terminal" }));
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
    expect(screen.getByRole("dialog", { name: "Find a session" })).toBeTruthy();
    const input = screen.getByRole("combobox", { name: "Find a session" });
    fireEvent.change(input, { target: { value: "login" } });
    expect(screen.queryByText("Import gaps")).toBeNull();
    fireEvent.keyDown(input, { key: "Enter" });
    expect(onPick).toHaveBeenCalledWith(sessions[1]);
  });
  it("in the finder ↓ moves the active row while focus stays in the field; Escape closes it", () => {
    const onPick = vi.fn(), keyTarget = { current: null };
    render(<Switcher sessions={sessions} current="" onPick={onPick} keyTarget={keyTarget} />);
    act(() => { keyTarget.current(key("KeyK", { key: "k" })); });
    const input = screen.getByRole("combobox", { name: "Find a session" });
    input.focus();
    const active = () => screen.getAllByRole("option").find((o) => o.getAttribute("aria-selected") === "true")?.textContent;
    expect(active()).toContain("Spec freeze");
    fireEvent.keyDown(input, { key: "ArrowDown" });
    expect(active()).toContain("Fix the login");
    expect(input.getAttribute("aria-activedescendant")).toBe(screen.getAllByRole("option")[1].id);
    expect(document.activeElement).toBe(input);
    fireEvent.keyDown(input, { key: "Enter" });
    expect(onPick).toHaveBeenCalledWith(sessions[1]);
  });
  it("the finder opens with focus in its field and gives focus back to where it was on Escape", () => {
    const keyTarget = { current: null };
    render(<><button type="button">Opener</button><Switcher sessions={sessions} current="" onPick={() => {}} keyTarget={keyTarget} /></>);
    const opener = screen.getByRole("button", { name: "Opener" });
    opener.focus();
    act(() => { keyTarget.current(key("KeyK", { key: "k" })); });
    expect(document.activeElement).toBe(screen.getByRole("combobox", { name: "Find a session" }));
    fireEvent(screen.getByRole("dialog", { name: "Find a session" }), new Event("cancel", { cancelable: true }));
    expect(screen.queryByRole("dialog", { name: "Find a session" })).toBeNull();
    expect(document.activeElement).toBe(opener);
  });
  it("the finder says when nothing matches", () => {
    const keyTarget = { current: null };
    render(<Switcher sessions={sessions} current="" onPick={() => {}} keyTarget={keyTarget} />);
    act(() => { keyTarget.current(key("KeyK", { key: "k" })); });
    fireEvent.change(screen.getByRole("combobox", { name: "Find a session" }), { target: { value: "zzz" } });
    expect(screen.getByText("No running session matches.")).toBeTruthy();
  });
  it("Alt+K lists the sessions in their fixed order, not by recent use", () => {
    localStorage.setItem("stack.mru", JSON.stringify([...sessions].reverse().map((s) => s.key)));
    const keyTarget = { current: null };
    render(<Switcher sessions={sessions} current="" onPick={() => {}} keyTarget={keyTarget} />);
    act(() => { keyTarget.current(key("KeyK", { key: "k" })); });
    const items = screen.getAllByRole("option").map((o) => o.textContent);
    sessions.forEach((s, i) => expect(items[i]).toContain(s.title));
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

const teamViews = [
  { team: { id: "t_0123456789abcdef", name: "shop", agents: ["claude-1"], members: [{ sessionId: "cc-a1", agent: "claude-1", role: "leader" }] } },
  { team: { id: "t_fedcba9876543210", name: "docs", agents: ["claude-1", "claude-3"], members: [] } },
  { team: { id: "t_1111111111111111", name: "adhoc", members: [{ sessionId: "cc-x9", agent: "claude-4", role: "member" }] } }, // formed by agents, no leader: not offered
  { team: { id: "t_2222222222222222", name: "research", members: [{ sessionId: "cc-l1", agent: "claude-4", role: "leader" }] } }, // a leader formed it: offered to every session
];

describe("SessionRail teams", () => {
  const expand = () => fireEvent.click(screen.getByRole("button", { name: "Expand sessions" }));

  it("a team session shows its team and offers to leave it", () => {
    const onLeaveTeam = vi.fn();
    const { container } = render(<SessionRail sessions={sessions} current="" onPick={() => {}} onAgent={() => {}} teams={teamViews} onAddToTeam={() => {}} onLeaveTeam={onLeaveTeam} />);
    expand();
    const row = container.querySelector('[data-session="claude-1/a1"]').closest("[data-row]");
    expect(row.textContent).toContain("shop");
    fireEvent.click(screen.getByRole("button", { name: "Leave team shop" }));
    expect(onLeaveTeam).toHaveBeenCalledWith(sessions[0], "t_0123456789abcdef");
  });

  it("a session the leader spawned shows its task", () => {
    const views = [{ ...teamViews[0], tasks: [{ id: "k_1", title: "Fix the tests", spawnAgent: "claude-1", assignee: "cc-a1", status: "assigned" }] }];
    const { container } = render(<SessionRail sessions={sessions} current="" onPick={() => {}} onAgent={() => {}} teams={views} onAddToTeam={() => {}} onLeaveTeam={() => {}} />);
    expand();
    const row = container.querySelector('[data-session="claude-1/a1"]').closest("[data-row]");
    expect(row.textContent).toContain("spawned: Fix the tests");
  });

  it("add to team lists the standing teams of the session's agent and the teams a leader formed", () => {
    const onAddToTeam = vi.fn();
    render(<SessionRail sessions={sessions} current="" onPick={() => {}} onAgent={() => {}} teams={teamViews} onAddToTeam={onAddToTeam} onLeaveTeam={() => {}} />);
    expand();
    const pick = screen.getByRole("combobox", { name: "Add Fix the login to a team" });
    const values = [...pick.querySelectorAll("option")].map((o) => o.value).filter(Boolean);
    expect(values).toEqual(["t_0123456789abcdef", "t_fedcba9876543210", "t_2222222222222222"]);
    fireEvent.change(pick, { target: { value: "t_fedcba9876543210" } });
    expect(onAddToTeam).toHaveBeenCalledWith(sessions[1], "t_fedcba9876543210");
  });

  it("an agent in no standing team is offered only the teams a leader formed", () => {
    render(<SessionRail sessions={sessions} current="" onPick={() => {}} onAgent={() => {}} teams={teamViews} onAddToTeam={() => {}} onLeaveTeam={() => {}} />);
    expand();
    const pick = screen.getByRole("combobox", { name: "Add Import gaps to a team" });
    expect([...pick.querySelectorAll("option")].map((o) => o.value).filter(Boolean)).toEqual(["t_2222222222222222"]);
  });

  it("no team actions without a team to offer", () => {
    render(<SessionRail sessions={sessions} current="" onPick={() => {}} onAgent={() => {}} teams={teamViews.slice(0, 3)} onAddToTeam={() => {}} onLeaveTeam={() => {}} />);
    expand();
    expect(screen.queryByRole("combobox", { name: "Add Import gaps to a team" })).toBeNull();
  });
});

describe("SessionRail team errors", () => {
  it("shows why a team change failed", () => {
    render(<SessionRail sessions={sessions} current="" onPick={() => {}} onAgent={() => {}} teams={teamViews}
      onAddToTeam={() => {}} onLeaveTeam={() => {}} teamError="phei: no running agent session" />);
    fireEvent.click(screen.getByRole("button", { name: "Expand sessions" }));
    expect(screen.getByRole("alert").textContent).toContain("no running agent session");
  });
});
