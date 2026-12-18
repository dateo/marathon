import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, fireEvent, act, within } from "@testing-library/react";

let reportAt = "2026-12-03T10:00:00Z";
let sessions = [];
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async () => ({ worker: { connected: true }, reportAt, report: { sessions } })),
}));
let finish;
vi.mock("@/lib/hostops", () => ({ runHostOp: vi.fn(() => new Promise((r) => { finish = r; })) }));
const { SessionsPage } = await import("@/pages/Sessions");
const { Toaster } = await import("@/components/common");

HTMLDialogElement.prototype.showModal ||= function showModal() { this.open = true; };
HTMLDialogElement.prototype.close ||= function close() { this.open = false; };
afterEach(cleanup);
const S = { agent: "claude-2", id: "0b9c1f6e-1111-4222-8333-444455556666", title: "Old audit", cwd: "/w", lastActivity: 1764756000, live: { status: "idle", tmux: "code:3" } };

describe("Deleting a running session", () => {
  it("says what happens at once (a toast), and the row goes before the next list", async () => {
    sessions = [S];
    render(<><Toaster /><SessionsPage activity={{ agents: [] }} query={new URLSearchParams()} open={null} onSignedOut={() => {}} /></>);
    fireEvent.click(await screen.findByRole("button", { name: "Delete Old audit" }));
    fireEvent.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Delete session" }));
    expect(screen.getByRole("status").textContent).toBe("Ending “Old audit” on claude-2, then deleting it…");
    expect(screen.getByText("Ending…")).toBeTruthy();
    // Done; the host's list still has it (it is listed every 30 s), the page does not show it.
    await act(async () => { finish({ lines: ["Deleted."] }); });
    expect(screen.queryByText(/then deleting it/)).toBeNull();
    expect(screen.queryByText("Old audit")).toBeNull();
  });
});
