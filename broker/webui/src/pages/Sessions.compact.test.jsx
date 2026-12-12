import { describe, it, expect, afterEach } from "vitest";
import { render, screen, cleanup } from "@testing-library/react";
const { SessionPanel } = await import("@/pages/Sessions");

const id = "0b9c1f6e-1111-4222-8333-444455556666";
const panel = (s) => render(<SessionPanel s={{ agent: "claude-1", id, title: "Fix the login", lastActivity: 1, live: null, ...s }} busy="" op={() => {}} onDelete={() => {}} onClose={() => {}} />);

// #110: how often a session's context was compacted, and the hint to split work.
describe("Sessions detail: compactions", () => {
  afterEach(cleanup);

  it("counts them and suggests splitting a session that keeps compacting", () => {
    panel({ compactions: 3 });
    expect(screen.getByText("Compactions").nextElementSibling?.textContent ?? screen.getByText("3")).toBeTruthy();
    expect(screen.getByText(/compacted 3 times/)).toBeTruthy();
  });

  it("shows how much of the input came from the cache (#111)", () => {
    panel({ usage: { input: 100, cacheWrite: 100, cacheRead: 800 } });
    expect(screen.getByText("80 %")).toBeTruthy();
  });

  it("gives no hint for one compaction", () => {
    panel({ compactions: 1 });
    expect(screen.queryByText(/compacted 1 times/)).toBeNull();
    expect(screen.queryByText(/Hand the rest on/)).toBeNull();
  });
});
