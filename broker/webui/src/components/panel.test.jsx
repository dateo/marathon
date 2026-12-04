import { describe, it, expect, afterEach } from "vitest";
import { render, cleanup, act } from "@testing-library/react";
import { SidePanel } from "@/components/panel";

afterEach(cleanup);

// The panel focuses its title when it opens or shows another item, not on every
// render: a title that is an element (the rename field) is new each time.
describe("SidePanel focus", () => {
  it("a re-render with an element title keeps focus where the user is", () => {
    const title = () => <span>Fix login</span>;
    const { rerender, getByLabelText } = render(<SidePanel title={title()} titleKey="s1" onClose={() => {}}><input aria-label="name" /></SidePanel>);
    getByLabelText("name").focus();
    rerender(<SidePanel title={title()} titleKey="s1" onClose={() => {}}><input aria-label="name" /></SidePanel>);
    expect(document.activeElement).toBe(getByLabelText("name"));
  });
  it("another item moves focus to its title", () => {
    const { rerender, getByLabelText, getByRole } = render(<SidePanel title="One" onClose={() => {}}><input aria-label="name" /></SidePanel>);
    getByLabelText("name").focus();
    rerender(<SidePanel title="Two" onClose={() => {}}><input aria-label="name" /></SidePanel>);
    expect(document.activeElement).toBe(getByRole("heading", { name: "Two" }));
  });
});

describe("SidePanel and the on-screen keyboard", () => {
  it("lifts itself above a keyboard that covers the page (iOS), and back down", () => {
    const listeners = {};
    const vv = { height: 844, offsetTop: 0, addEventListener: (e, f) => { listeners[e] = f; }, removeEventListener: () => {} };
    const saved = Object.getOwnPropertyDescriptor(window, "visualViewport");
    Object.defineProperty(window, "visualViewport", { value: vv, configurable: true });
    Object.defineProperty(window, "innerHeight", { value: 844, configurable: true });
    try {
      const { getByRole } = render(<SidePanel title="New session" onClose={() => {}}>x</SidePanel>);
      const aside = getByRole("complementary");
      vv.height = 508; // the keyboard takes 336 px
      act(() => listeners.resize());
      expect(aside.style.bottom).toBe("336px");
      vv.height = 844;
      act(() => listeners.resize());
      expect(aside.style.bottom).toBe("");
    } finally {
      if (saved) Object.defineProperty(window, "visualViewport", saved); else delete window.visualViewport;
    }
  });
});
