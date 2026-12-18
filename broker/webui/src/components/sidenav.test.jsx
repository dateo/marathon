import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, fireEvent, within } from "@testing-library/react";

vi.mock("@/lib/api", () => ({ api: vi.fn(() => Promise.resolve([])) }));
const { SideNav, readCollapsed } = await import("@/components/sidenav");

afterEach(() => { cleanup(); localStorage.clear(); location.hash = ""; });

const activity = { agents: [
  { agent: "claude-1", sessions: [
    { sessionId: "a1", pane: "%1", title: "Spec freeze", status: "busy", step: "Running tests", since: 1 },
    { sessionId: "a2", pane: "%2", title: "Fix the login", status: "idle", waiting: "permission", since: 2 },
  ] },
] };
const nav = (props = {}) => render(<SideNav page="agents" chat={null} activity={activity} waiting={2} admin={false} connected onSignOut={() => {}} {...props} />);

describe("SideNav", () => {
  it("lists the pages with the inbox count, Settings for everyone, Sign-in only for admins", () => {
    localStorage.setItem("stack.nav.collapsed", "0");
    nav({ page: "inbox" });
    const pages = screen.getByRole("navigation", { name: "Pages" });
    expect(within(pages).getAllByRole("link").map((a) => a.textContent)).toEqual(["Agents", "Sessions", "claude-1Terminal", "Inbox2", "Usage", "Containers", "MCP", "Teams", "Artifacts", "Channels", "Settings"]);
    expect(within(pages).getByRole("link", { name: /Inbox/ }).getAttribute("aria-current")).toBe("page");
    cleanup();
    expect(within(pages).queryByRole("link", { name: "Sign-in" })).toBeNull();
    nav({ admin: true });
    expect(screen.getByRole("link", { name: "Sign-in" })).toBeTruthy();
  });
  it("shows the running sessions on every page: a row opens the conversation, the icon the tmux window", () => {
    localStorage.setItem("stack.nav.collapsed", "0");
    location.hash = "#/usage";
    nav({ page: "usage" });
    const run = screen.getByRole("region", { name: "Running sessions" });
    expect(within(run).getByText("1 waiting")).toBeTruthy();
    expect(within(run).getByText("Running tests")).toBeTruthy();
    fireEvent.click(within(run).getByText("Spec freeze"));
    expect(location.hash).toBe("#/chat/claude-1/a1?from=%23%2Fusage");
    const term = within(run).getByRole("link", { name: "Fix the login in the terminal" });
    expect(term.getAttribute("href")).toContain("pane=%252");
  });
  it("writes on the dark navigation only in inks made for it (4.5:1 in both themes)", () => {
    // jsdom computes no colours; the page inks (faint, muted, warning, danger, fg) are
    // made for the page ground and fall under 4.5:1 on nav-bg in the light theme.
    localStorage.setItem("stack.nav.collapsed", "0");
    nav();
    const aside = screen.getByRole("complementary", { name: "Navigation" });
    const pageInk = [...aside.querySelectorAll("[class]")].filter((el) => /(^|\s)text-(faint|muted|warning|danger|fg)(\s|$)/.test(el.getAttribute("class")));
    expect(pageInk.map((el) => el.textContent)).toEqual([]);
    // Attention counts: danger ground, brand-ink text (Mobile 3.2).
    expect(within(aside).getByText("1 waiting").className).toMatch(/bg-danger.*text-brand-ink/);
    expect(within(aside).getByText("Running sessions").parentElement.className).toMatch(/text-nav-section/);
  });
  it("lists each agent's tmux under Sessions, opening in the page", () => {
    localStorage.setItem("stack.nav.collapsed", "0");
    location.hash = "#/terminal/claude-1?pane=%252&back=%23%2Fusage";
    nav({ page: "terminal", terminal: { agent: "claude-1", pane: "%2" } });
    const terms = screen.getByRole("list", { name: "Terminals" });
    const link = within(terms).getByRole("link", { name: /claude-1/ });
    // Moving between terminals keeps the page Back returns to.
    expect(link.getAttribute("href")).toBe("#/terminal/claude-1?back=%23%2Fusage");
    expect(link.getAttribute("aria-current")).toBe("page");
    expect(screen.getByRole("link", { name: "Sessions" }).getAttribute("aria-current")).toBe("page");
    // The session tmux shows is the current one in the list.
    const run = screen.getByRole("region", { name: "Running sessions" });
    expect(within(run).getByText("Fix the login").closest("[aria-current]")).toBeTruthy();
  });
  it("collapses to icons and dots, and keeps the choice", () => {
    localStorage.setItem("stack.nav.collapsed", "0");
    const { container } = nav();
    fireEvent.click(screen.getByRole("button", { name: "Collapse the navigation" }));
    expect(localStorage.getItem("stack.nav.collapsed")).toBe("1");
    expect(document.documentElement.dataset.nav).toBe("collapsed");
    expect(screen.queryByText("Spec freeze")).toBeNull();
    expect(container.querySelectorAll("[data-session]")).toHaveLength(2);
    expect(screen.getByRole("link", { name: "Inbox, 2 waiting" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Expand the navigation" })).toBeTruthy();
  });
  it("starts collapsed on narrow screens unless chosen", () => {
    expect(readCollapsed({ innerWidth: 900, localStorage })).toBe(true);
    expect(readCollapsed({ innerWidth: 1440, localStorage })).toBe(false);
    localStorage.setItem("stack.nav.collapsed", "0");
    expect(readCollapsed({ innerWidth: 900, localStorage })).toBe(false);
  });
});
