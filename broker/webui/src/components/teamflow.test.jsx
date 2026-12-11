import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, fireEvent, waitFor } from "@testing-library/react";

const calls = [];
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path, body, method) => {
    calls.push({ path, body, method });
    return body === undefined ? { t_0123456789abcdef: { pstack: true } } : body;
  }),
}));
const { TeamFlow } = await import("@/components/teamboard");

afterEach(() => { cleanup(); calls.length = 0; });

describe("TeamFlow", () => {
  it("shows the team's switches and saves a change with both values", async () => {
    render(<TeamFlow team="t_0123456789abcdef" admin />);
    const pstack = await screen.findByRole("checkbox", { name: "pstack" });
    const goal = screen.getByRole("checkbox", { name: "Goal" });
    expect(pstack.checked).toBe(true);
    expect(goal.checked).toBe(false);
    fireEvent.click(goal);
    await waitFor(() => expect(calls.at(-1)).toEqual({ path: "/api/teamflows/t_0123456789abcdef", body: { pstack: true, goal: true }, method: "PUT" }));
    expect(goal.checked).toBe(true);
  });

  it("starts with both off for a team without settings", async () => {
    render(<TeamFlow team="t_ffffffffffffffff" admin />);
    expect((await screen.findByRole("checkbox", { name: "pstack" })).checked).toBe(false);
  });

  it("shows the switches disabled to a user who is not an admin", async () => {
    render(<TeamFlow team="t_0123456789abcdef" />);
    const pstack = await screen.findByRole("checkbox", { name: "pstack" });
    expect(pstack.checked).toBe(true);
    expect(pstack.disabled).toBe(true);
    expect(screen.getByRole("checkbox", { name: "Goal" }).disabled).toBe(true);
    expect(calls.filter((c) => c.method === "PUT")).toEqual([]);
  });
});
