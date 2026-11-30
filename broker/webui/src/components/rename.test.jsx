import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, fireEvent, waitFor } from "@testing-library/react";

const calls = [];
vi.mock("@/lib/api", () => ({ api: vi.fn(async (path, body) => { calls.push([path, body]); return { ok: true }; }) }));
const { RenameTitle } = await import("@/components/rename");

afterEach(() => { cleanup(); calls.length = 0; });

describe("RenameTitle", () => {
  it("Enter saves the trimmed name for the session", async () => {
    const done = vi.fn();
    render(<RenameTitle agent="claude-1" session="s1" title="Old" onDone={done} />);
    fireEvent.click(screen.getByRole("button", { name: "Rename session" }));
    const box = screen.getByRole("textbox", { name: "Session name" });
    fireEvent.change(box, { target: { value: "  Fix login  " } });
    fireEvent.keyDown(box, { key: "Enter" });
    await waitFor(() => expect(done).toHaveBeenCalled());
    expect(calls).toEqual([["/api/session/rename", { agent: "claude-1", session: "s1", name: "Fix login" }]]);
  });
  it("Esc cancels without saving", () => {
    render(<RenameTitle agent="claude-1" session="s1" title="Old" />);
    fireEvent.click(screen.getByRole("button", { name: "Rename session" }));
    fireEvent.keyDown(screen.getByRole("textbox", { name: "Session name" }), { key: "Escape" });
    expect(calls).toEqual([]);
    expect(screen.getByText("Old")).toBeTruthy();
  });
});
