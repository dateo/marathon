import { describe, it, expect, vi } from "vitest";
import { createSwitchKeys } from "@/lib/switchkeys";

const down = (code, extra = {}) => ({ type: "keydown", code, key: extra.key || code, altKey: true, shiftKey: false, ...extra });
const altUp = { type: "keyup", code: "AltLeft", key: "Alt", altKey: false };

function setup(count = 4) {
  const a = { cycleOpen: vi.fn(), cycleMove: vi.fn(), cycleCommit: vi.fn(), cycleCancel: vi.fn(), search: vi.fn(), step: vi.fn() };
  return { a, k: createSwitchKeys(a, () => count) };
}

describe("createSwitchKeys", () => {
  it("Alt+` opens with index 1 and further presses move, wrapping", () => {
    const { a, k } = setup(3);
    expect(k.handle(down("Backquote"))).toBe(true);
    expect(a.cycleOpen).toHaveBeenCalledWith(1);
    k.handle(down("Backquote"));
    k.handle(down("Backquote"));
    expect(a.cycleMove.mock.calls.map((c) => c[0])).toEqual([2, 0]);
  });
  it("Shift+Alt+` moves back", () => {
    const { a, k } = setup(3);
    k.handle(down("Backquote"));
    k.handle(down("Backquote", { shiftKey: true }));
    expect(a.cycleMove).toHaveBeenCalledWith(0);
  });
  it("releasing Alt commits the selected index", () => {
    const { a, k } = setup();
    k.handle(down("Backquote"));
    k.handle(down("Backquote"));
    expect(k.handle(altUp)).toBe(true);
    expect(a.cycleCommit).toHaveBeenCalledWith(2);
    expect(k.state().cycling).toBe(false);
  });
  it("Escape cancels", () => {
    const { a, k } = setup();
    k.handle(down("Backquote"));
    expect(k.handle(down("Escape", { altKey: true, key: "Escape" }))).toBe(true);
    expect(a.cycleCancel).toHaveBeenCalled();
    expect(k.handle(altUp)).toBe(false);
    expect(a.cycleCommit).not.toHaveBeenCalled();
  });
  it("Alt+K calls search", () => {
    const { a, k } = setup();
    expect(k.handle(down("KeyK", { key: "k" }))).toBe(true);
    expect(a.search).toHaveBeenCalled();
  });
  it("Alt+ArrowDown/Up call step(+1/-1)", () => {
    const { a, k } = setup();
    k.handle(down("ArrowDown"));
    k.handle(down("ArrowUp"));
    expect(a.step.mock.calls.map((c) => c[0])).toEqual([1, -1]);
  });
  it("Alt+b is not consumed", () => {
    const { k } = setup();
    expect(k.handle(down("KeyB", { key: "b" }))).toBe(false);
  });
  it("keys without Alt are not consumed", () => {
    const { k } = setup();
    expect(k.handle(down("Backquote", { altKey: false }))).toBe(false);
    expect(k.handle(down("KeyK", { altKey: false, key: "k" }))).toBe(false);
  });
  it("releasing Alt without a cycle is not consumed", () => {
    const { k } = setup();
    expect(k.handle(altUp)).toBe(false);
  });
  it("with fewer than 2 sessions Alt+` is consumed but opens nothing", () => {
    const { a, k } = setup(1);
    expect(k.handle(down("Backquote"))).toBe(true);
    expect(a.cycleOpen).not.toHaveBeenCalled();
  });
  it("losing focus while cycling cancels", () => {
    const { a, k } = setup();
    k.handle(down("Backquote"));
    k.blur();
    expect(a.cycleCancel).toHaveBeenCalled();
    expect(k.state().cycling).toBe(false);
  });
});
