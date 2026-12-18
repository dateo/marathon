import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, fireEvent, act } from "@testing-library/react";

let release, refuse;
vi.mock("@/lib/api", () => ({ api: vi.fn(() => new Promise((r, j) => { release = r; refuse = j; })) }));
const { StopButton, STOP_WAIT_MS } = await import("@/components/stop");
const { Composer } = await import("@/pages/Chat");

afterEach(() => { cleanup(); vi.useRealTimers(); });

describe("StopButton", () => {
  it("says Stopping… at once and until the session stops working", async () => {
    vi.useFakeTimers();
    render(<StopButton agent="claude-2" session="s1" />);
    fireEvent.click(screen.getByRole("button", { name: "Stop" }));
    const b = screen.getByRole("button", { name: "Stopping…" });
    expect(b.disabled).toBe(true);
    await act(async () => { release({}); });
    expect(screen.getByRole("button", { name: "Stopping…" })).toBeTruthy(); // Esc sent; Claude has not stopped yet
    await act(async () => { vi.advanceTimersByTime(STOP_WAIT_MS + 1); });
    expect(screen.getByRole("button", { name: "Stop" }).disabled).toBe(false); // the session still works: Stop again
  });

  it("is danger-outline, and a failure stays beside it instead of a toast", async () => {
    vi.useFakeTimers();
    render(<StopButton agent="claude-2" session="s1" />);
    const b = screen.getByRole("button", { name: "Stop" });
    expect(b.className).toContain("text-danger");
    fireEvent.click(b);
    await act(async () => { refuse(new Error("The agent did not answer.")); });
    await act(async () => { vi.advanceTimersByTime(60000); });
    expect(screen.getByRole("alert").textContent).toContain("Could not stop the agent: The agent did not answer");
  });
});

describe("Composer Stop", () => {
  const act1 = { pane: "%1", window: "1" };
  it("puts Stop in Send's place while the agent works and the box is empty; typing brings Send back", () => {
    render(<Composer live act={act1} onSend={async () => ({})} stop={{ agent: "claude-2", session: "s1" }} />);
    expect(screen.getByRole("button", { name: "Stop" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Send" })).toBeNull();
    fireEvent.change(screen.getByLabelText("Message to the agent"), { target: { value: "also the docs" } });
    expect(screen.getByRole("button", { name: "Send" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Stop" })).toBeNull();
  });

  it("shows a failed Stop in the composer's error line", async () => {
    render(<Composer live act={act1} onSend={async () => ({})} stop={{ agent: "claude-2", session: "s1" }} />);
    fireEvent.click(screen.getByRole("button", { name: "Stop" }));
    await act(async () => { refuse(new Error("no relay")); });
    expect(screen.getByRole("alert").textContent).toContain("Could not stop the agent: no relay");
  });

  it("has only Send when the agent does not work", () => {
    render(<Composer live act={act1} onSend={async () => ({})} />);
    expect(screen.queryByRole("button", { name: "Stop" })).toBeNull();
    expect(screen.getByRole("button", { name: "Send" })).toBeTruthy();
  });
});
