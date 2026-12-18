import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, act, fireEvent } from "@testing-library/react";
import { Toaster, showToast, hideToast, toast, TOAST_MS, useToastDock, requestWord } from "@/components/common";

afterEach(() => { cleanup(); vi.useRealTimers(); });

describe("toast", () => {
  it("is announced politely and can carry a link to act on it", () => {
    render(<Toaster />);
    act(() => toast("Decision from Kim: Bash", { href: "#/inbox/r/x1", label: "Open" }));
    const host = screen.getByRole("status");
    expect(host.getAttribute("aria-live")).toBe("polite");
    expect(host.textContent).toContain("Decision from Kim: Bash");
    expect(screen.getByRole("link", { name: "Open" }).getAttribute("href")).toBe("#/inbox/r/x1");
  });

  it("closes on Dismiss before its time", () => {
    render(<Toaster />);
    act(() => toast("Saved."));
    fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
    expect(screen.queryByText("Saved.")).toBeNull();
  });

  it("goes after its time", () => {
    vi.useFakeTimers();
    render(<Toaster />);
    act(() => toast("Saved."));
    act(() => vi.advanceTimersByTime(TOAST_MS + 1));
    expect(screen.queryByText("Saved.")).toBeNull();
  });

  it("holds while the pointer is on it and starts its time again when it leaves", () => {
    vi.useFakeTimers();
    render(<Toaster />);
    act(() => toast("Saved."));
    const t = screen.getByText("Saved.").closest("[data-toast]");
    act(() => vi.advanceTimersByTime(TOAST_MS - 100));
    fireEvent.mouseEnter(t);
    act(() => vi.advanceTimersByTime(TOAST_MS * 3));
    expect(screen.getByText("Saved.")).toBeTruthy();
    fireEvent.mouseLeave(t);
    act(() => vi.advanceTimersByTime(TOAST_MS - 100));
    expect(screen.getByText("Saved.")).toBeTruthy(); // a full TOAST_MS again
    act(() => vi.advanceTimersByTime(200));
    expect(screen.queryByText("Saved.")).toBeNull();
  });

  it("holds while focus is in it; Escape dismisses it", () => {
    vi.useFakeTimers();
    render(<Toaster />);
    act(() => toast("Saved.", { href: "#/x", label: "Show" }));
    const link = screen.getByRole("link", { name: "Show" });
    fireEvent.focus(link);
    act(() => vi.advanceTimersByTime(TOAST_MS * 3));
    expect(screen.getByText("Saved.")).toBeTruthy();
    fireEvent.keyDown(link, { key: "Escape" });
    expect(screen.queryByText("Saved.")).toBeNull();
  });

  it("shows one at a time: a new toast replaces the shown one", () => {
    render(<Toaster />);
    act(() => toast("First."));
    act(() => toast("Second."));
    expect(screen.queryByText("First.")).toBeNull();
    expect(screen.getByText("Second.")).toBeTruthy();
    expect(screen.getAllByRole("button", { name: "Dismiss" })).toHaveLength(1);
  });

  it("keeps a live notice until it is hidden, updating it in place", () => {
    vi.useFakeTimers();
    render(<Toaster />);
    act(() => showToast("job", { text: "Update · 0:01", spin: true }));
    act(() => vi.advanceTimersByTime(TOAST_MS * 4));
    act(() => showToast("job", { text: "Update · 0:21", spin: true }));
    expect(screen.getByText("Update · 0:21")).toBeTruthy();
    act(() => hideToast("job"));
    expect(screen.queryByText(/Update/)).toBeNull();
  });

  it("sits in a dock above a page's own bottom controls when the page has one", () => {
    function Page() {
      const dock = useToastDock();
      return <div ref={dock} data-testid="composer" />;
    }
    render(<><Toaster /><Page /></>);
    act(() => toast("Sent."));
    expect(screen.getByTestId("composer").contains(screen.getByText("Sent."))).toBe(true);
  });
});

describe("requestWord", () => {
  it("uses the inbox's words for a request", () => {
    expect(requestWord({ kind: "permission" })).toBe("Decision");
    expect(requestWord({ kind: "ask" })).toBe("Question");
    expect(requestWord({ kind: "idle", openItems: ["a", "b"] })).toBe("2 open points");
  });
});
