import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, fireEvent } from "@testing-library/react";

let jobs = [];
const now = "2026-12-03T10:01:05Z";
vi.mock("@/lib/api", () => ({ api: vi.fn(async () => ({ jobs: jobs.map((job) => ({ job })), now })) }));
const { HostJobBar, elapsed, hostJobNotice } = await import("@/components/hostjob");
const { Toaster } = await import("@/components/common");

afterEach(cleanup);
const t = Date.parse(now);

describe("hostJobNotice", () => {
  it("says the running step and time, on every page but Containers", () => {
    const job = { id: "j1", title: "Update claude-2", state: "running", labels: ["Pull", "Build", "Recreate"], step: 1, started: "2026-12-03T10:00:00Z", ended: "0001-01-01T00:00:00Z" };
    const n = hostJobNotice(job, "agents", "", t);
    expect(n.text).toBe("Update claude-2 · Build (2 of 3) · 1:05");
    expect(n.spin).toBe(true);
    expect(n.action.href).toBe("#/containers/job/j1");
    expect(hostJobNotice(job, "containers", "", t)).toBeNull();
  });
  it("says how it ended for a short while, then nothing", () => {
    const job = { id: "j2", title: "Restart claude-1", state: "failed", error: "exit 1", step: 0, started: "2026-12-03T10:00:00Z", ended: "2026-12-03T10:01:00Z" };
    expect(hostJobNotice(job, "sessions", "", t)).toMatchObject({ text: "Restart claude-1 · Failed: exit 1", tone: "danger", spin: false });
    expect(hostJobNotice(job, "sessions", "", t + 60000)).toBeNull();
  });
  it("formats the time it has run", () => {
    expect(elapsed("2026-12-03T10:00:00Z", Date.parse("2026-12-03T10:02:07Z"))).toBe("2:07");
  });
});

describe("HostJobBar", () => {
  it("shows a running operation as a toast, not a banner", async () => {
    jobs = [{ id: "j1", title: "Update claude-2", state: "running", labels: ["Build"], step: 0, started: "2026-12-03T10:00:00Z", ended: "0001-01-01T00:00:00Z" }];
    render(<><Toaster /><HostJobBar page="agents" /></>);
    const toast = await screen.findByText(/Update claude-2 · Build/);
    expect(toast.closest("[aria-live]")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Details" }).getAttribute("href")).toBe("#/containers/job/j1");
  });
});

describe("HostJobBar failure", () => {
  it("shows a failed operation as a danger banner that stays until dismissed, not as a toast", async () => {
    jobs = [{ id: "j3", title: "Restart claude-1", state: "failed", error: "exit 1", step: 0, started: "2026-12-03T10:00:00Z", ended: "2026-12-03T10:01:00Z" }];
    render(<><Toaster /><HostJobBar page="agents" /></>);
    const banner = await screen.findByRole("alert");
    expect(banner.textContent).toContain("Restart claude-1 failed.");
    expect(banner.textContent).toContain("The host worker reported: exit 1.");
    expect(screen.queryByRole("status")?.textContent || "").not.toContain("Restart claude-1");
    fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
    expect(screen.queryByRole("alert")).toBeNull();
  });
});
