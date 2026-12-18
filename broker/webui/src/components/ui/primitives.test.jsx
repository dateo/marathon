import { describe, it, expect, afterEach, vi } from "vitest";
import { useState } from "react";
import { render, screen, fireEvent, cleanup, act } from "@testing-library/react";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Segment, SegmentedControl } from "@/components/ui/toggle-group";
import { Tip } from "@/components/ui/tooltip";
import { HelpPopover } from "@/components/ui/popover";
import { ConfirmDialog } from "@/components/ui/dialog";

// What users see of the shared primitives: keyboard per the dateo Tabs,
// Tooltip, Popover and Dialog cards (jsdom: no layout, no top layer).
HTMLDialogElement.prototype.showModal ||= function showModal() { this.open = true; };
HTMLDialogElement.prototype.close ||= function close() { this.open = false; };
globalThis.ResizeObserver ||= class { observe() {} unobserve() {} disconnect() {} };
afterEach(cleanup);
// Radix moves roving focus in a timeout after the key.
const key = async (el, k) => { fireEvent.keyDown(el, { key: k }); await act(() => new Promise((r) => setTimeout(r, 0))); };

function ThreeTabs() {
  const [v, setV] = useState("a");
  return (
    <Tabs value={v} onValueChange={setV}>
      <TabsList aria-label="Parts">
        <TabsTrigger value="a">Alpha</TabsTrigger><TabsTrigger value="b">Beta</TabsTrigger><TabsTrigger value="c">Gamma</TabsTrigger>
      </TabsList>
      <TabsContent value={v}>Panel {v}</TabsContent>
    </Tabs>
  );
}

describe("Tabs", () => {
  it("are one tab stop; ←/→ move and show, Home/End jump, the panel follows", async () => {
    render(<ThreeTabs />);
    const tabs = screen.getAllByRole("tab");
    const stops = () => [screen.getByRole("tablist"), ...screen.getAllByRole("tab")].filter((e) => e.tabIndex === 0);
    expect(stops()).toHaveLength(1);
    act(() => tabs[0].focus());
    await key(tabs[0], "ArrowRight");
    expect(document.activeElement).toBe(tabs[1]);
    expect(tabs[1].getAttribute("aria-selected")).toBe("true");
    expect(screen.getByRole("tabpanel").textContent).toBe("Panel b");
    expect(tabs[1].getAttribute("aria-controls")).toBe(screen.getByRole("tabpanel").id);
    await key(tabs[1], "End");
    expect(screen.getByRole("tabpanel").textContent).toBe("Panel c");
    await key(tabs[2], "ArrowRight"); // wraps
    expect(screen.getByRole("tabpanel").textContent).toBe("Panel a");
    await key(tabs[0], "ArrowLeft");
    await key(tabs[2], "Home");
    expect(document.activeElement).toBe(tabs[0]);
    expect(screen.getAllByRole("tab").filter((t) => t.tabIndex === 0)).toEqual([tabs[0]]); // only the current tab is a stop
  });
});

describe("SegmentedControl", () => {
  it("is a radio group: Tab enters at the chosen one, ←/→ move, a press chooses, never nothing chosen", async () => {
    const pick = vi.fn();
    render(<SegmentedControl aria-label="Range" value="1h" onValueChange={pick}><Segment value="15m">15 min</Segment><Segment value="1h">1 h</Segment></SegmentedControl>);
    expect(screen.getByRole("radiogroup", { name: "Range" })).toBeTruthy();
    const [a, b] = screen.getAllByRole("radio");
    expect(b.getAttribute("aria-checked")).toBe("true");
    const group = screen.getByRole("radiogroup");
    expect([group, a, b].filter((e) => e.tabIndex === 0)).toEqual([group]); // one tab stop
    act(() => group.focus()); // Tab lands on the group, which hands focus to the chosen one
    expect(document.activeElement).toBe(b);
    await key(b, "ArrowLeft");
    expect(document.activeElement).toBe(a);
    expect(pick).not.toHaveBeenCalled(); // moving does not choose
    fireEvent.click(a);
    expect(pick).toHaveBeenCalledWith("15m");
    pick.mockClear();
    fireEvent.click(b); // the chosen one again: stays chosen
    expect(pick).not.toHaveBeenCalled();
  });
});

describe("Tip", () => {
  it("shows an icon button's label on keyboard focus and hides on Escape; the button keeps its name", async () => {
    render(<Tip label="Close" kbd="Esc"><button type="button" aria-label="Close the pane">x</button></Tip>);
    const b = screen.getByRole("button", { name: "Close the pane" });
    expect(b.getAttribute("title")).toBeNull();
    act(() => b.focus());
    expect((await screen.findByRole("tooltip")).textContent).toBe("CloseEsc");
    fireEvent.keyDown(document.activeElement, { key: "Escape" });
    expect(screen.queryByRole("tooltip")).toBeNull();
  });
});

describe("HelpPopover", () => {
  it("opens on press as a labelled dialog, keeps focus on the button, and Escape closes it", async () => {
    render(<HelpPopover label="About the cache column">Share of the input read from the prompt cache.</HelpPopover>);
    const b = screen.getByRole("button", { name: "About the cache column" });
    expect(b.getAttribute("aria-expanded")).toBe("false");
    act(() => b.focus());
    fireEvent.click(b);
    const panel = await screen.findByRole("dialog", { name: "About the cache column" });
    expect(panel.textContent).toContain("prompt cache");
    expect(b.getAttribute("aria-expanded")).toBe("true");
    expect(document.activeElement).toBe(b);
    fireEvent.keyDown(document.activeElement, { key: "Escape" });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(b);
  });
});

describe("ConfirmDialog", () => {
  it("is an alert dialog with Cancel first and focused; Escape cancels; on phones the action is last", () => {
    const onCancel = vi.fn();
    render(<ConfirmDialog open title="Delete team shop?" action="Delete team" tone="danger" onConfirm={() => {}} onCancel={onCancel}>It ends the team.</ConfirmDialog>);
    const d = screen.getByRole("alertdialog", { name: "Delete team shop?" });
    expect(d.getAttribute("aria-describedby")).toBe(screen.getByText("It ends the team.").id);
    const buttons = screen.getAllByRole("button");
    expect(buttons.map((b) => b.textContent)).toEqual(["Cancel", "Delete team"]);
    expect(document.activeElement).toBe(buttons[0]);
    expect(buttons[0].parentElement.className).toMatch(/flex-col .*sm:flex-row/); // stacked, action at the bottom, on phones
    fireEvent(d, new Event("cancel", { cancelable: true }));
    expect(onCancel).toHaveBeenCalled();
  });
});
