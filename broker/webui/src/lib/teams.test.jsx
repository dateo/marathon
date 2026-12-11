import { describe, it, expect, vi } from "vitest";
import { renderHook, act, waitFor } from "@testing-library/react";

const calls = [];
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path, body, method) => {
    calls.push([path, body, method]);
    if (path === "/api/me") return { admin };
    return body === undefined && !method ? answer : {};
  }),
}));
let answer = [{ team: { id: "t_0123456789abcdef" } }];
let admin = true;
const { useTeams } = await import("@/lib/teams");

describe("useTeams", () => {
  it("loads phei's teams and adds or takes out a session by its phei id", async () => {
    const { result } = renderHook(() => useTeams());
    await waitFor(() => expect(result.current.teams).toHaveLength(1));
    await waitFor(() => expect(result.current.add).toBeTypeOf("function"));
    const s = { agent: "claude-1", sessionId: "abc" };
    await act(() => result.current.add(s, "t_0123456789abcdef"));
    await act(() => result.current.leave(s, "t_0123456789abcdef"));
    expect(calls).toContainEqual(["/api/phei/teams/t_0123456789abcdef/members", { session_id: "cc-abc" }, undefined]);
    expect(calls).toContainEqual(["/api/phei/teams/t_0123456789abcdef/members/cc-abc", undefined, "DELETE"]);
  });

  it("offers no team changes to a user who is not an admin", async () => {
    admin = false;
    const { result } = renderHook(() => useTeams());
    await waitFor(() => expect(result.current.teams).toHaveLength(1));
    await act(async () => {});
    expect(result.current.add).toBeUndefined();
    expect(result.current.leave).toBeUndefined();
    admin = true;
  });

  it("anything but a list (an older broker) gives no teams", async () => {
    answer = { agents: [] };
    const { result } = renderHook(() => useTeams());
    await waitFor(() => expect(calls.length).toBeGreaterThan(0));
    await act(async () => {});
    expect(result.current.teams).toEqual([]);
  });
});
