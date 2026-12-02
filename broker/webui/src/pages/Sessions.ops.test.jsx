import { describe, it, expect, afterEach } from "vitest";
import { render, screen, cleanup } from "@testing-library/react";
const { RowOps } = await import("@/pages/Sessions");

// A running session can be deleted once its turn has finished; the host worker
// ends it first. A session working on a turn cannot.

const id = "0b9c1f6e-1111-4222-8333-444455556666";
const ops = (s, act) => render(<RowOps s={{ agent: "claude-1", title: "Fix the login", ...s }} act={act} busy="" op={() => {}} onDelete={() => {}} big />);

describe("Sessions RowOps", () => {
  afterEach(cleanup);

  it("an ended session can be resumed and deleted", () => {
    ops({ id, live: null });
    expect(screen.getByRole("button", { name: /Resume/ })).toBeTruthy();
    expect(screen.getByRole("button", { name: /Delete/ }).title).toBe("Delete transcript and file history");
  });

  it("a running session whose turn finished offers Reply and Delete, not Resume", () => {
    ops({ id, live: { pid: 42, status: "idle" } }, { waitingItem: "item-1", waiting: "idle", status: "idle" });
    expect(screen.getByRole("link", { name: /Reply/ })).toBeTruthy();
    expect(screen.queryByRole("button", { name: /Resume/ })).toBeNull();
    expect(screen.getByRole("button", { name: /Delete/ }).title).toMatch(/^End the running session/);
  });

  it("a session working on a turn cannot be deleted", () => {
    ops({ id, live: { pid: 42, status: "busy" } }, { status: "busy" });
    expect(screen.queryByRole("button", { name: /Delete/ })).toBeNull();
    expect(screen.getByText("Running")).toBeTruthy();
  });
});
