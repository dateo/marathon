import { describe, it, expect, afterEach, beforeEach, vi } from "vitest";
import { render, screen, cleanup, fireEvent, within, act } from "@testing-library/react";
import { TabBar } from "@/components/tabbar";
import { resetHistoryForTests, trackHistory } from "@/lib/history";

HTMLDialogElement.prototype.showModal ||= function showModal() { this.open = true; };
HTMLDialogElement.prototype.close ||= function close() { this.open = false; };
const settle = () => act(() => new Promise((r) => setTimeout(r, 30)));
beforeEach(async () => { resetHistoryForTests(); location.hash = "#/agents"; await settle(); trackHistory(); });
afterEach(async () => { cleanup(); await settle(); }); // a closed sheet goes back over its entry a moment later

const activity = { agents: [{ agent: "claude-1", sessions: [{ sessionId: "s1", pane: "%1", title: "Fix the login", waiting: "permission" }] }] };

describe("TabBar", () => {
  it("has the pages used most as tabs with the inbox's attention count", () => {
    render(<TabBar page="inbox" waiting={3} admin={false} connected onSignOut={() => {}} />);
    const bar = screen.getByRole("navigation", { name: "Pages" });
    const inbox = within(bar).getByRole("link", { name: /Inbox/ });
    expect(inbox.getAttribute("aria-current")).toBe("page");
    expect(inbox.className).toMatch(/shadow-\[inset_0_var\(--marker-w\)_0_var\(--brand\)\]/); // the marker on the top edge
    const badge = within(bar).getByLabelText("3 waiting");
    expect(badge.className).toMatch(/bg-danger/);
    expect(badge.className).toMatch(/text-brand-ink/);
  });
  it("caps the count at 99+", () => {
    render(<TabBar page="agents" waiting={140} admin={false} connected onSignOut={() => {}} />);
    expect(screen.getByLabelText("140 waiting").textContent).toBe("99+");
  });
  it("More opens the whole map: every page of the side navigation, the running sessions and Sign out", () => {
    const out = vi.fn();
    render(<TabBar page="usage" waiting={2} admin={false} connected onSignOut={out} activity={activity} />);
    fireEvent.click(screen.getByRole("button", { name: "More" }));
    const sheet = screen.getByRole("dialog", { name: "More pages" });
    const pages = within(sheet).getByRole("navigation", { name: "All pages" });
    expect(within(pages).getAllByRole("link").map((a) => a.textContent)).toEqual(
      ["Agents", "Sessions", "claude-1Terminal", "Inbox2", "Usage", "Containers", "MCP", "Teams", "Artifacts", "Channels", "Settings"]);
    expect(within(pages).getByRole("link", { name: "Usage" }).getAttribute("aria-current")).toBe("page");
    expect(within(sheet).getByRole("heading", { name: "Running sessions" })).toBeTruthy();
    expect(within(sheet).getByRole("link", { name: /^Fix the login.*waiting$/ }).getAttribute("href")).toMatch(/^#\/chat\/claude-1\/s1/);
    fireEvent.click(within(sheet).getByRole("button", { name: "Sign out" }));
    expect(out).toHaveBeenCalled();
  });
  it("lists the admin pages for admins and marks More when one of its pages is open", () => {
    render(<TabBar page="settings" waiting={0} admin connected={false} onSignOut={() => {}} />);
    expect(screen.getByRole("button", { name: "More" }).getAttribute("aria-current")).toBe("page");
    fireEvent.click(screen.getByRole("button", { name: "More" }));
    expect(screen.getByRole("link", { name: "Settings" }).getAttribute("aria-current")).toBe("page");
    expect(screen.getByRole("link", { name: "Sign-in" })).toBeTruthy();
    expect(screen.getByText("Not connected")).toBeTruthy();
  });
  it("the phone's Back closes the More sheet and stays on the page", async () => {
    render(<TabBar page="agents" waiting={0} admin={false} connected onSignOut={() => {}} />);
    fireEvent.click(screen.getByRole("button", { name: "More" }));
    expect(screen.getByRole("dialog", { name: "More pages" }).open).toBe(true);
    history.back();
    await settle();
    expect(screen.queryByRole("dialog", { name: "More pages" })).toBeNull();
    expect(document.querySelector("dialog[aria-labelledby=\"more-title\"]").open).toBe(false);
    expect(location.hash).toBe("#/agents");
  });
  it("Close takes the sheet's history entry with it: Back then leaves the page", async () => {
    location.hash = "#/sessions";
    await settle();
    render(<TabBar page="sessions" waiting={0} admin={false} connected onSignOut={() => {}} />);
    fireEvent.click(screen.getByRole("button", { name: "More" }));
    fireEvent.click(within(screen.getByRole("dialog", { name: "More pages" })).getByRole("button", { name: "Close" }));
    await settle();
    history.back();
    await settle();
    expect(location.hash).toBe("#/agents");
  });
});
