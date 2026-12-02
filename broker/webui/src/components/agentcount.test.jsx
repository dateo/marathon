import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, fireEvent, cleanup, within } from "@testing-library/react";

// The Agents card: add and remove agents of both kinds; a change is saved to
// .env and applied at once.

const calls = [];
let rows;
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  sleep: () => new Promise((r) => setTimeout(r, 1)),
  api: vi.fn(async (path, body) => {
    calls.push({ path, body });
    if (path === "/api/env") return { env: { rows } };
    if (path === "/api/env/save") return { id: "j1" };
    if (path === "/api/containers/action") return { id: "j2" };
    if (path.startsWith("/api/containers/job")) return { job: { state: "done" } };
    return {};
  }),
}));

const { AgentCountCard, countOf, KINDS } = await import("@/components/agentcount");

afterEach(() => { cleanup(); calls.length = 0; location.hash = ""; });

describe("countOf", () => {
  it("reads the counts, an older profile, and the defaults", () => {
    expect(countOf([{ key: "AGENT_COUNT", value: "7" }], KINDS[0])).toBe(7);
    expect(countOf([{ key: "COMPOSE_PROFILES", value: "instances-4" }], KINDS[0])).toBe(4);
    expect(countOf([], KINDS[0])).toBe(2);
    expect(countOf([], KINDS[1])).toBe(1);
    expect(countOf([{ key: "LOCAL_AGENT_COUNT", value: "0" }], KINDS[1])).toBe(0);
  });
});

describe("AgentCountCard", () => {
  it("adds an agent and applies the configuration", async () => {
    rows = [{ key: "AGENT_COUNT", value: "5" }, { key: "LOCAL_AGENT_COUNT", value: "1" }];
    render(<AgentCountCard onSignedOut={() => {}} />);
    fireEvent.click(await screen.findByRole("button", { name: "Add claude-6" }));
    await vi.waitFor(() => expect(location.hash).toBe("#/containers/job/j2"));
    expect(calls.find((c) => c.path === "/api/env/save").body).toEqual({ set: { AGENT_COUNT: "6" } });
    expect(calls.find((c) => c.path === "/api/containers/action").body).toEqual({ action: "apply" });
  });

  it("asks before removing the last local agent and names its running sessions", async () => {
    rows = [{ key: "AGENT_COUNT", value: "2" }, { key: "LOCAL_AGENT_COUNT", value: "2" }];
    render(<AgentCountCard onSignedOut={() => {}} sessionsOf={(a) => (a === "claude-local-2" ? 3 : 0)} />);
    fireEvent.click(await screen.findByRole("button", { name: "Remove claude-local-2" }));
    expect(calls.some((c) => c.path === "/api/env/save")).toBe(false);
    expect(screen.getByRole("alertdialog").textContent).toContain("3 sessions run");
    const dialog = screen.getByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove claude-local-2" }));
    await vi.waitFor(() => expect(calls.find((c) => c.path === "/api/env/save")?.body).toEqual({ set: { LOCAL_AGENT_COUNT: "1" } }));
  });

  it("cannot remove below zero or act while an operation runs", async () => {
    rows = [{ key: "AGENT_COUNT", value: "1" }, { key: "LOCAL_AGENT_COUNT", value: "0" }];
    const { unmount } = render(<AgentCountCard onSignedOut={() => {}} />);
    expect((await screen.findByRole("button", { name: /Remove an agent \(Local-model agents\)/ })).disabled).toBe(true);
    unmount();
    render(<AgentCountCard disabled onSignedOut={() => {}} />);
    expect((await screen.findByRole("button", { name: "Add claude-2" })).disabled).toBe(true);
  });
});
