import { describe, it, expect, afterEach } from "vitest";
import { render, screen, cleanup } from "@testing-library/react";
import { AgentsPage } from "@/pages/Agents";
import { termLink } from "@/lib/format";

// An agent without a Claude login offers to log it in, in a terminal.

afterEach(cleanup);

const agent = (name, email) => ({ agent: name, identity: email ? { email } : {}, sessions: [], runs: [], connected: true });

describe("AgentsPage login", () => {
  it("offers Log in only for agents without a login", () => {
    render(<AgentsPage activity={{ agents: [agent("claude-1", "dev@example.org"), agent("claude-2", "")], now: new Date().toISOString() }} theme="light" />);
    const links = screen.getAllByRole("link", { name: /Log in/ });
    expect(links).toHaveLength(1);
    expect(links[0].getAttribute("href")).toBe(termLink("claude-2", "", "/#/agents", "login"));
    expect(screen.getByText("Not logged in")).toBeTruthy();
  });

  it("puts the login mode into the terminal link", () => {
    expect(termLink("claude-2", "", "/#/agents", "login")).toContain("mode=login");
    expect(termLink("claude-2", "%3", "/#/agents")).not.toContain("mode");
  });
});
