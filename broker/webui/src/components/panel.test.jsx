import { describe, it, expect, afterEach, vi } from "vitest";
import { render, cleanup, act, fireEvent } from "@testing-library/react";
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
      expect(aside.hasAttribute("data-keyboard")).toBe(true); // no home indicator above the keyboard
      vv.height = 844;
      act(() => listeners.resize());
      expect(aside.style.bottom).toBe("");
      expect(aside.hasAttribute("data-keyboard")).toBe(false);
    } finally {
      if (saved) Object.defineProperty(window, "visualViewport", saved); else delete window.visualViewport;
    }
  });
});

// Mobile 4.5: the panel is fixed to the bottom of the screen, so its last block
// (the footer with Allow, Deny or Start, else the body) keeps clear of the home
// indicator, and its right edge of the notch in landscape. jsdom has no layout,
// so this checks the safe-area utilities (index.css) are on the right blocks.
describe("SidePanel safe areas", () => {
  it("the footer keeps its buttons above the home indicator", () => {
    const { getByRole } = render(<SidePanel title="Request" onClose={() => {}} foot={<button type="button">Allow</button>}>x</SidePanel>);
    const foot = getByRole("button", { name: "Allow" }).parentElement;
    expect(foot.className).toMatch(/(^| )pb-safe( |$)/);
    expect(foot.className).toMatch(/(^| )pr-safe-5( |$)/);
  });
  it("without a footer the body keeps clear of it", () => {
    const { getByText } = render(<SidePanel title="New session" onClose={() => {}}><p>Loading</p></SidePanel>);
    const body = getByText("Loading").parentElement;
    expect(body.className).toMatch(/(^| )pb-safe-5( |$)/);
  });
});

// F02: Escape must not throw away an answer being typed (SideSheetStates).
describe("SidePanel and Escape", () => {
  it("closes on Escape from an empty field or the panel itself", () => {
    const close = vi.fn();
    const { getByLabelText } = render(<SidePanel title="Request" onClose={close}><textarea aria-label="Answer" /></SidePanel>);
    fireEvent.keyDown(getByLabelText("Answer"), { key: "Escape" });
    expect(close).toHaveBeenCalledTimes(1);
  });
  it("stays open on Escape while an answer is typed, so the text is kept", () => {
    const close = vi.fn();
    const { getByLabelText } = render(<SidePanel title="Request" onClose={close}><textarea aria-label="Answer" /><input aria-label="Reason" /></SidePanel>);
    fireEvent.change(getByLabelText("Answer"), { target: { value: "Use the staging database" } });
    fireEvent.keyDown(getByLabelText("Answer"), { key: "Escape" });
    fireEvent.change(getByLabelText("Reason"), { target: { value: "x" } });
    fireEvent.keyDown(getByLabelText("Reason"), { key: "Escape" });
    expect(close).not.toHaveBeenCalled();
    expect(getByLabelText("Answer").value).toBe("Use the staging database");
  });
  it("leaves Escape to a dialog open above the panel", () => {
    const close = vi.fn();
    render(<SidePanel title="Request" onClose={close}><dialog open aria-label="Confirm" /></SidePanel>);
    fireEvent.keyDown(document.body, { key: "Escape" });
    expect(close).not.toHaveBeenCalled();
  });
  it("on phones starts with Back, which closes it", () => {
    const close = vi.fn();
    const { getByRole } = render(<SidePanel title="Request" onClose={close}>x</SidePanel>);
    fireEvent.click(getByRole("button", { name: "Back" }));
    expect(close).toHaveBeenCalled();
  });
});
