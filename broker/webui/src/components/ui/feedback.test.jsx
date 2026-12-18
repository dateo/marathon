import { describe, it, expect, afterEach, vi } from "vitest";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { render, screen, cleanup, act, fireEvent } from "@testing-library/react";
import { Banner } from "@/components/ui/banner";
import { RegionState, RefreshFailed, SKELETON_DELAY_MS } from "@/components/ui/region-state";
import { BrokerBanner } from "@/components/brokerbanner";
import { onRetry, setConnected } from "@/lib/connection";

afterEach(() => { cleanup(); vi.useRealTimers(); act(() => setConnected(true)); });

describe("Banner", () => {
  it("is an alert only for danger, named by its title", () => {
    render(<Banner tone="danger" title="The feed failed." text="Retry later." />);
    const b = screen.getByRole("alert");
    expect(b.getAttribute("aria-labelledby")).toBe(screen.getByText("The feed failed.").id);
    cleanup();
    render(<Banner tone="warning" title="Read-only." />);
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getByRole("status").textContent).toContain("Read-only.");
  });
});

describe("BrokerBanner", () => {
  it("shows while the broker does not answer, tries again on request, and goes when it answers", () => {
    const retry = vi.fn();
    onRetry(retry);
    render(<BrokerBanner />);
    expect(screen.queryByRole("alert")).toBeNull();
    act(() => setConnected(false));
    expect(screen.getByRole("alert").textContent).toContain("The session broker does not answer.");
    fireEvent.click(screen.getByRole("button", { name: "Try now" }));
    expect(retry).toHaveBeenCalledTimes(1);
    act(() => setConnected(true));
    expect(screen.queryByRole("alert")).toBeNull();
  });
});

describe("RegionState", () => {
  it("shows nothing for 300ms, then a skeleton; busy all along", () => {
    vi.useFakeTimers();
    const { container } = render(<RegionState status="loading" object="sessions" />);
    expect(container.querySelector("[aria-busy=true]").textContent).toBe("Loading sessions");
    expect(container.querySelector(".skel")).toBeNull();
    act(() => vi.advanceTimersByTime(SKELETON_DELAY_MS + 1));
    expect(container.querySelector(".skel")).toBeTruthy();
  });

  it("says what failed, keeps the cause, and retries", async () => {
    const retry = vi.fn(async () => {});
    render(<RegionState status="error" object="sessions" error="timeout" onRetry={retry} />);
    const alert = screen.getByRole("alert");
    expect(alert.textContent).toContain("The sessions could not be loaded.");
    expect(alert.textContent).toContain("The broker answered: timeout.");
    await act(async () => { fireEvent.click(screen.getByRole("button", { name: "Retry" })); });
    expect(retry).toHaveBeenCalled();
  });

  it("leaves the outage to the banner: no alert of its own while the broker is down", () => {
    act(() => setConnected(false));
    render(<RegionState status="error" object="sessions" error="no broker" onRetry={() => {}} />);
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getByText("The sessions load when the session broker answers again.")).toBeTruthy();
  });

  it("names an empty region and shows the content when ready", () => {
    render(<RegionState status="none" title="No form for this request here." text="Answer it in the terminal." />);
    expect(screen.getByText("No form for this request here.")).toBeTruthy();
    cleanup();
    render(<RegionState status="ready" object="x"><p>content</p></RegionState>);
    expect(screen.getByText("content")).toBeTruthy();
  });

  it("RefreshFailed says a refresh failed, except during an outage", () => {
    render(<RefreshFailed error="timeout" />);
    expect(screen.getByRole("alert").textContent).toContain("The last refresh failed (timeout)");
    act(() => setConnected(false));
    expect(screen.queryByRole("alert")).toBeNull();
  });
});

// jsdom does not apply media queries, so the reduced-motion table is checked in the CSS itself.
describe("reduced motion", () => {
  const css = readFileSync(join(process.cwd(), "src/index.css"), "utf8");
  const reduce = css.slice(css.indexOf("@media (prefers-reduced-motion: reduce)"));
  const block = reduce.slice(0, reduce.indexOf("\n}\n"));

  it("stills spinners, pulses, skeletons and shimmers, and keeps colour and opacity changes", () => {
    for (const sel of [".animate-spin", ".animate-pulse", ".skel", ".shimmer"]) expect(block).toContain(sel);
    expect(block).toMatch(/transition-property: color[^;]*opacity/);
    expect(block).toContain(".toast-in { animation-name: fade-in; }");
  });

  it("has no global kill switch that also drops colour and opacity feedback", () => {
    expect(css).not.toMatch(/transition:\s*none\s*!important/);
    expect(css).not.toMatch(/\*[^{]*\{\s*animation:\s*none\s*!important;\s*transition/);
  });
});
