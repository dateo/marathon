import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, act, fireEvent } from "@testing-library/react";
import { Toaster, showToast, toast } from "@/components/common";

afterEach(cleanup);

describe("toast", () => {
  it("can carry a link to act on it", () => {
    render(<Toaster />);
    act(() => toast("claude-2 waits for you: Allow Bash?", { href: "#/inbox/r/x1", label: "Open" }));
    expect(screen.getByText("claude-2 waits for you: Allow Bash?")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Open" }).getAttribute("href")).toBe("#/inbox/r/x1");
  });

  it("closes on its button before its time", () => {
    render(<Toaster />);
    act(() => toast("Saved."));
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(screen.queryByText("Saved.")).toBeNull();
  });

  it("closes a live notice too", () => {
    render(<Toaster />);
    act(() => showToast("broker", { tone: "danger", text: "The session broker does not answer." }));
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(screen.queryByText("The session broker does not answer.")).toBeNull();
  });

  it("goes after its time", () => {
    vi.useFakeTimers();
    try {
      render(<Toaster />);
      act(() => toast("Saved."));
      act(() => vi.advanceTimersByTime(5001));
      expect(screen.queryByText("Saved.")).toBeNull();
    } finally { vi.useRealTimers(); }
  });
});
