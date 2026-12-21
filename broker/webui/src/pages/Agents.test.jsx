import { describe, it, expect, afterEach, onTestFinished, vi } from "vitest";
import { render, screen, cleanup, fireEvent, waitFor, within } from "@testing-library/react";

const calls = [];
let failResume = "";
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path, body) => { calls.push([path, body]); if (failResume && path.endsWith("/resume")) throw new Error(failResume); return { ok: true }; }),
}));
const { AgentsPage, mood } = await import("@/pages/Agents");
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

  it("a local agent shows its model and is not offered a login", () => {
    const local = { ...agent("claude-local-1", ""), local: true, model: "qwen" };
    render(<AgentsPage activity={{ agents: [local], now: new Date().toISOString() }} theme="light" />);
    expect(screen.getByText("Local agent · qwen")).toBeTruthy();
    expect(screen.queryByText("Not logged in")).toBeNull();
    expect(screen.queryByRole("link", { name: /Log in/ })).toBeNull();
    expect(screen.queryByRole("link", { name: /Terminal/ })).toBeNull(); // no terminal, only the conversation
  });

  it("puts the login mode into the terminal link", () => {
    expect(termLink("claude-2", "", "/#/agents", "login")).toContain("mode=login");
    expect(termLink("claude-2", "%3", "/#/agents")).not.toContain("mode");
  });
});

describe("AgentsPage after a restart", () => {
  const restarted = (agent) => ({ ...agent, restarted: [
    { sessionId: "s1", cwd: "/w/shop", window: "claude", team: "", title: "Port the API" },
    { sessionId: "s2", cwd: "/w/docs", window: "claude", team: "t_0123456789abcdef", title: "Write the docs" },
  ] });
  afterEach(() => { calls.length = 0; failResume = ""; });

  it("lists the sessions a restart stopped, each with Resume and ×, and Resume all", async () => {
    render(<AgentsPage activity={{ agents: [restarted(agent("claude-2", "dev@example.org"))], now: new Date().toISOString() }} theme="light" />);
    const box = screen.getByText(/Stopped by restart/).closest("[data-restarted]");
    expect(within(box).getByText("Port the API")).toBeTruthy();
    fireEvent.click(within(box).getByRole("button", { name: "Resume all" }));
    await waitFor(() => expect(calls.filter((c) => c[0] === "/api/restarted/resume")).toHaveLength(2));
  });

  it("drops a resumed or forgotten session from the list at once", async () => {
    render(<AgentsPage activity={{ agents: [restarted(agent("claude-2", "dev@example.org"))], now: new Date().toISOString() }} theme="light" />);
    const box = screen.getByText(/Stopped by restart/).closest("[data-restarted]");
    fireEvent.click(within(box).getByRole("button", { name: "Resume Port the API" }));
    await waitFor(() => expect(calls).toContainEqual(["/api/restarted/resume", { agent: "claude-2", session: "s1" }]));
    await waitFor(() => expect(screen.queryByText("Port the API")).toBeNull());
    expect(screen.queryByRole("button", { name: "Resume all" })).toBeNull(); // one left
    fireEvent.click(screen.getByRole("button", { name: "Forget Write the docs" }));
    await waitFor(() => expect(calls).toContainEqual(["/api/restarted/dismiss", { agent: "claude-2", session: "s2" }]));
    await waitFor(() => expect(screen.queryByText(/Stopped by restart/)).toBeNull());
  });

  it("shows why a resume failed", async () => {
    failResume = "this agent has no session s1";
    render(<AgentsPage activity={{ agents: [restarted(agent("claude-2", "dev@example.org"))], now: new Date().toISOString() }} theme="light" />);
    fireEvent.click(screen.getByRole("button", { name: "Resume Port the API" }));
    expect(await screen.findByText(/no session s1/)).toBeTruthy();
  });
});

describe("Agents moods", () => {
  const now = Math.floor(Date.now() / 1000);
  it("a question on screen waits, even with background shells running", () => {
    expect(mood({ status: "waiting", waitingFor: "input needed", shells: 2, since: now })).toBe("waiting");
    expect(mood({ status: "idle", shells: 2, since: now })).toBe("background");
  });
  it("the bubble says the session waits in the terminal, and why", () => {
    const s = { sessionId: "q1", status: "waiting", waitingFor: "input needed", shells: 2, since: now, title: "Fix login", step: "Running tests" };
    render(<AgentsPage activity={{ agents: [{ ...agent("claude-1", "dev@example.org"), sessions: [s] }], now: new Date().toISOString() }} theme="light" />);
    expect(screen.getByText("Waits for you in the terminal")).toBeTruthy();
    expect(screen.getByText("input needed")).toBeTruthy();
    expect(screen.getByText("Running tests")).toBeTruthy();
  });
  it("a phei question keeps its own words", () => {
    const s = { sessionId: "q1", status: "waiting", waitingFor: "input needed", waiting: "ask", since: now };
    render(<AgentsPage activity={{ agents: [{ ...agent("claude-1", "dev@example.org"), sessions: [s] }], now: new Date().toISOString() }} theme="light" />);
    expect(screen.getByText("Has a question for you")).toBeTruthy();
  });
});

describe("AgentsPage name and icon", () => {
  it("shows the name and icon, the Anthropic login as a badge, and lets an admin change them", async () => {
    const { setAgentLooks } = await import("@/lib/agentlooks");
    onTestFinished(() => setAgentLooks([]));
    const a = { ...agent("claude-1", "dev@example.org"), look: { name: "Reviewer", icon: "claude", from: "env" } };
    setAgentLooks([a]);
    render(<AgentsPage activity={{ agents: [a], now: new Date().toISOString() }} theme="light" admin />);
    expect(screen.getByText("Reviewer")).toBeTruthy();
    expect(screen.getByRole("img", { name: "Claude" })).toBeTruthy();
    expect(screen.getByText("Anthropic · dev@example.org")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Name and icon of claude-1" }));
    const name = await screen.findByLabelText("Name");
    expect(name.value).toBe(""); // the .env label is the placeholder, not a value to save
    expect(name.placeholder).toBe("Reviewer");
    fireEvent.change(name, { target: { value: "Ops" } });
    fireEvent.click(screen.getByRole("radio", { name: /NVIDIA/, hidden: true }));
    calls.length = 0;
    fireEvent.click(screen.getByRole("button", { name: "Save", hidden: true }));
    await waitFor(() => expect(calls).toEqual([["/api/agents/look", { agent: "claude-1", name: "Ops", icon: "nvidia" }]]));
  });

  it("offers no editing to non-admins", () => {
    render(<AgentsPage activity={{ agents: [agent("claude-1", "dev@example.org")], now: new Date().toISOString() }} theme="light" />);
    expect(screen.queryByRole("button", { name: /Name and icon/ })).toBeNull();
    expect(screen.getByText("claude-1")).toBeTruthy();
  });
});
