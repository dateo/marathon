import { describe, it, expect, afterEach, beforeAll, vi } from "vitest";
import { render, cleanup, act } from "@testing-library/react";

// Every page has exactly one h1, and its headings go down one level at a time
// (Interface rules › Accessibility, F21): the side navigation before the page
// carries no heading that would come before the h1.

const now = Math.floor(Date.now() / 1000);
const activity = { agents: [
  { agent: "claude-1", connected: true, identity: { email: "dev@example.org" }, sessions: [
    { sessionId: "s1", pane: "%1", window: "code:1", title: "Checkout payment retries", status: "busy", step: "Editing cart.go", since: now - 60, started: now - 3600, cwd: "/w/shop" }] },
  { agent: "claude-2", connected: true, sessions: [] }] };
const item = { id: "r1", kind: "ask", agent: "claude-1", sessionId: "s1", pane: "%1", sessionTitle: "Checkout payment retries", cwd: "/w/shop", created: new Date().toISOString(), summary: "Which version?" };

vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  sleep: () => new Promise((r) => setTimeout(r, 1)),
  signIn: vi.fn(),
  api: vi.fn(async (path) => {
    if (path.startsWith("/api/activity")) return activity;
    if (path.startsWith("/api/chat?")) return { cursor: 1, size: 1, more: false, reset: true, entries: [{ id: "u1", kind: "user", ts: new Date().toISOString(), text: "Fix it" }] };
    if (path.startsWith("/api/sessions")) return { sessions: [{ agent: "claude-1", id: "s1", title: "Checkout payment retries", lastActivity: now, usage: { output: 10 } }], reportAt: now };
    if (path.startsWith("/api/mcp")) return { config: { hash: "a", servers: [] }, agents: [], olderRelays: [] };
    if (path.startsWith("/api/phei/teams")) return [];
    if (path.startsWith("/api/usage")) throw new Error("no answer");
    if (path.startsWith("/api/artifacts")) return { artifacts: [] };
    if (path.startsWith("/api/channels")) return { channels: [] };
    return {};
  }),
}));

HTMLDialogElement.prototype.showModal ||= function showModal() { this.open = true; };
HTMLDialogElement.prototype.close ||= function close() { this.open = false; };

let pages;
beforeAll(async () => {
  globalThis.ResizeObserver ||= class { observe() {} unobserve() {} disconnect() {} };
  const { SideNav } = await import("@/components/sidenav");
  const nav = (page) => <SideNav page={page} chat={null} terminal={null} activity={activity} waiting={1} admin connected onSignOut={() => {}} />;
  const m = {
    Agents: await import("@/pages/Agents"), Inbox: await import("@/pages/Inbox"), Usage: await import("@/pages/Usage"),
    Sessions: await import("@/pages/Sessions"), MCP: await import("@/pages/MCP"), SignIn: await import("@/pages/SignInSettings"),
    Settings: await import("@/pages/Settings"), Channels: await import("@/pages/Channels"), Artifacts: await import("@/pages/Artifacts"),
    Teams: await import("@/pages/Teams"), Containers: await import("@/pages/Containers"), Chat: await import("@/pages/Chat"),
    Login: await import("@/pages/Login"), Frame: await import("@/components/terminalframe"), Panels: await import("@/pages/Panels"),
  };
  const out = () => {};
  pages = {
    agents: <>{nav("agents")}<m.Agents.AgentsPage activity={activity} theme="light" admin /></>,
    inbox: <>{nav("inbox")}<m.Inbox.InboxPage items={[item]} updated={new Date()} /></>,
    "inbox with a request open": <>{nav("inbox")}<m.Inbox.InboxPage items={[item]} updated={new Date()} openId="r1" panelOpen />
      <m.Panels.ItemPanel item={item} onClose={out} onDone={out} onReplied={out} onSignedOut={out} /></>,
    "inbox, empty": <>{nav("inbox")}<m.Inbox.InboxPage items={[]} updated={new Date()} /></>,
    usage: <>{nav("usage")}<m.Usage.UsagePage range="7d" metric="cost" onSignedOut={out} /></>,
    sessions: <>{nav("sessions")}<m.Sessions.SessionsPage activity={activity} query={new URLSearchParams()} open={null} onSignedOut={out} /></>,
    mcp: <>{nav("mcp")}<m.MCP.MCPPage onSignedOut={out} /></>,
    signin: <>{nav("signin")}<m.SignIn.SignInSettingsPage onSignedOut={out} /></>,
    settings: <>{nav("settings")}<m.Settings.SettingsPage admin onSignedOut={out} /></>,
    channels: <>{nav("channels")}<m.Channels.ChannelsPage onSignedOut={out} /></>,
    artifacts: <>{nav("artifacts")}<m.Artifacts.ArtifactsPage slug="" admin onSignedOut={out} /></>,
    teams: <>{nav("teams")}<m.Teams.TeamsPage activity={activity} admin onSignedOut={out} /></>,
    containers: <>{nav("containers")}<m.Containers.ContainersPage activity={activity} admin jobId="" onSignedOut={out} /></>,
    conversation: <>{nav("chat")}<m.Chat.ChatPage agent="claude-1" session="s1" activity={activity} inbox={[]} onSignedOut={out} /></>,
    terminal: <>{nav("terminal")}<m.Frame.TerminalFrame agent="claude-1" pane="%1" back="#/agents" mode="" at={{}} /></>,
    "sign in": <m.Login.LoginPage message="" onSignedIn={out} />,
  };
}, 60000); // imports every page

afterEach(cleanup);

// headings: the levels of the headings a reader meets, in order (hidden ones
// and those in closed dialogs left out).
function headings(root) {
  return [...root.querySelectorAll("h1, h2, h3, h4, h5, h6")]
    .filter((h) => !h.closest("dialog:not([open]), [hidden]"))
    .map((h) => [Number(h.tagName[1]), h.textContent.trim()]);
}

describe("headings per page", () => {
  it.each([
    "agents", "inbox", "inbox with a request open", "inbox, empty", "usage", "sessions", "mcp", "signin", "settings",
    "channels", "artifacts", "teams", "containers", "conversation", "terminal", "sign in",
  ])("%s: one h1, first, and no level skipped", async (name) => {
    const { container } = render(pages[name]);
    await act(async () => { await new Promise((r) => setTimeout(r, 30)); });
    const hs = headings(container);
    expect(hs.filter(([l]) => l === 1), JSON.stringify(hs)).toHaveLength(1);
    expect(hs[0][0], JSON.stringify(hs)).toBe(1);
    for (let i = 1; i < hs.length; i++) expect(hs[i][0], JSON.stringify(hs)).toBeLessThanOrEqual(hs[i - 1][0] + 1);
  });
});

describe("headings on their own pages", () => {
  it("the file viewer names the file in its h1", async () => {
    globalThis.fetch = async () => ({ status: 200, ok: true, headers: new Headers({ "content-type": "text/plain" }), text: async () => "row 1\n" });
    const { Viewer } = await import("@/pages/Viewer");
    const { container } = render(<Viewer agent="claude-1" path="/tmp/a.txt" line={0} />);
    await act(async () => { await new Promise((r) => setTimeout(r, 30)); });
    const hs = headings(container);
    expect(hs.filter(([l]) => l === 1)).toEqual([[1, "claude-1 /tmp/a.txt"]]);
    expect(hs[0][0]).toBe(1);
  });
});
