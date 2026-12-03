import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, fireEvent, act } from "@testing-library/react";

let release;
vi.mock("@/lib/api", () => ({ api: vi.fn(() => new Promise((r) => { release = r; })) }));
const { StopButton, STOP_WAIT_MS } = await import("@/components/stop");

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
});
