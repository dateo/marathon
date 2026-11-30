import { describe, it, expect, afterEach, vi } from "vitest";
import { render, cleanup } from "@testing-library/react";

// The real element draws on a canvas; a stand-in records what the page asks of it.
vi.mock("boopface/lite", () => ({}));
const calls = [];
class FakeFace extends HTMLElement {
  get view() { return "2d"; } // getter only, as the real one: React must not set it
  play(a) { calls.push(["play", a]); return this; }
  startWaiting(o) { calls.push(["startWaiting", o]); return Promise.resolve(this); }
  stopWaiting() { calls.push(["stopWaiting"]); return this; }
  sleep() { calls.push(["sleep"]); return this; }
  wake() { calls.push(["wake"]); return this; }
}
customElements.define("boop-face", FakeFace);
const { AgentFace, EXPRESSION } = await import("@/components/agentface");

afterEach(() => { cleanup(); calls.length = 0; });

describe("AgentFace", () => {
  it("a waiting session looks wary", () => {
    render(<AgentFace mood="waiting" color="#123456" />);
    expect(calls).toContainEqual(["play", "wary"]);
    expect(EXPRESSION.waiting).toBe("wary");
  });
  it("background shells wait in waves, and stop when it goes idle", () => {
    const { rerender } = render(<AgentFace mood="background" color="#123456" />);
    expect(calls).toContainEqual(["startWaiting", { variant: "wave" }]);
    rerender(<AgentFace mood="idle" color="#123456" />);
    expect(calls).toContainEqual(["stopWaiting"]);
  });
  it("the face takes the agent's colour; the eyes keep BoopFace's own", () => {
    const { container } = render(<AgentFace mood="idle" color="#123456" />);
    const el = container.querySelector("boop-face");
    expect(el.getAttribute("color")).toBe("#123456");
    expect(el.hasAttribute("eye-color")).toBe(false);
    expect(el.view).toBe("2d"); // the default view; flat, no 3D head
    expect(el.getAttribute("auto-sleep")).toBe("0");
  });
});
