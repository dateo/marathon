import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, within } from "@testing-library/react";

// MCP servers: a local-model agent never gets the stack list (local-net, phei
// only), so the page neither asks to recreate it nor lists it as missing every
// stack server. An ordinary agent that does not see the list still gets the notice.

let mcp;
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path) => (path === "/api/mcp" ? mcp : {})),
}));

const { MCPPage } = await import("@/pages/MCP");

afterEach(() => cleanup());

const config = { hash: "abc", servers: [{ name: "gitlab", enabled: true, config: { type: "http", url: "http://gitlab-mcp:8000/mcp" } }] };

describe("MCPPage", () => {
  it("does not ask to recreate a local agent or list it under the stack servers", async () => {
    mcp = {
      config, worker: true, olderRelays: [],
      agents: [
        { agent: "claude-1", managed: true, servers: [{ name: "gitlab", status: "connected", source: "stack", tools: 12, toolBytes: 16400 }] },
        { agent: "claude-2", managed: false, servers: [] },
        { agent: "claude-local-1", managed: false, local: true, servers: [] },
      ],
    };
    render(<MCPPage onSignedOut={() => {}} />);
    expect(await screen.findByText(/claude-2 does not see the stack list yet/)).toBeTruthy();
    expect(screen.queryByText(/claude-local-1 does not see the stack list yet/)).toBeNull();
    const row = screen.getAllByText("gitlab")[0].closest("tr");
    expect(within(row).getByText("claude-1")).toBeTruthy();
    expect(within(row).queryByText("claude-local-1")).toBeNull();
    expect(within(row).getByText(/12 tools · ≈4[,.\s]?100 tokens/)).toBeTruthy();
    expect(screen.getByText(/does not reset running sessions' prompt cache/)).toBeTruthy();
  });
});
