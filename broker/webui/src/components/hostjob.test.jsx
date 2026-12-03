import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup } from "@testing-library/react";

let jobs = [];
const now = "2026-12-03T10:01:05Z";
vi.mock("@/lib/api", () => ({ api: vi.fn(async () => ({ jobs: jobs.map((job) => ({ job })), now })) }));
const { HostJobBar, elapsed } = await import("@/components/hostjob");

afterEach(cleanup);

describe("HostJobBar", () => {
  it("shows a running operation with its step and time, on every page but Containers", async () => {
    jobs = [{ id: "j1", title: "Update claude-2", state: "running", labels: ["Pull", "Build", "Recreate"], step: 1, started: "2026-12-03T10:00:00Z", ended: "0001-01-01T00:00:00Z" }];
    const { rerender } = render(<HostJobBar page="agents" />);
    const bar = await screen.findByRole("status");
    expect(bar.textContent).toContain("Update claude-2 · Build (2 of 3)");
    expect(screen.getByRole("link", { name: "Details" }).getAttribute("href")).toBe("#/containers/job/j1");
    rerender(<HostJobBar page="containers" />);
    expect(screen.queryByRole("status")).toBeNull();
  });
  it("says how it ended for a short while, then goes", async () => {
    jobs = [{ id: "j2", title: "Restart claude-1", state: "failed", error: "exit 1", step: 0, started: "2026-12-03T10:00:00Z", ended: "2026-12-03T10:01:00Z" }];
    render(<HostJobBar page="sessions" />);
    expect((await screen.findByRole("status")).textContent).toContain("Restart claude-1 · Failed: exit 1");
  });
  it("formats the time it has run", () => {
    expect(elapsed("2026-12-03T10:00:00Z", Date.parse("2026-12-03T10:02:07Z"))).toBe("2:07");
  });
});
