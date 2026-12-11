import { describe, it, expect, afterEach } from "vitest";
import { render, cleanup, act } from "@testing-library/react";
import { TerminalFrame } from "@/components/terminalframe";

afterEach(() => { cleanup(); history.replaceState(null, "", "/"); });

describe("TerminalFrame", () => {
  it("frames the terminal document and follows the window it shows", () => {
    const shown = [];
    const { container } = render(<TerminalFrame agent="claude-1" pane="%3" back="#/sessions" mode="" at={{}} onShown={(s) => shown.push(s)} />);
    const frame = container.querySelector("iframe");
    expect(frame.getAttribute("src")).toBe("/terminal.html#agent=claude-1&back=%2F%23%2Fsessions&embed=1&pane=%253");
    act(() => window.dispatchEvent(new MessageEvent("message", { origin: location.origin, source: frame.contentWindow, data: { type: "marathon-terminal", agent: "claude-1", pane: "%5" } })));
    expect(location.hash).toBe("#/terminal/claude-1?pane=%255&back=%23%2Fsessions");
    expect(shown.at(-1)).toEqual({ agent: "claude-1", pane: "%5" });
  });

  it("ignores messages from other windows", () => {
    render(<TerminalFrame agent="claude-1" pane="" back="#/agents" mode="" at={{}} />);
    act(() => window.dispatchEvent(new MessageEvent("message", { origin: location.origin, source: window, data: { type: "marathon-terminal", agent: "claude-9", pane: "%1" } })));
    expect(location.hash).toBe("");
  });
});
