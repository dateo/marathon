import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, fireEvent, within } from "@testing-library/react";
import { TabBar } from "@/components/tabbar";

HTMLDialogElement.prototype.showModal ||= function showModal() { this.open = true; };
HTMLDialogElement.prototype.close ||= function close() { this.open = false; };
afterEach(cleanup);

describe("TabBar", () => {
  it("has the pages used most as tabs, the inbox count, and the rest under More", () => {
    const out = vi.fn();
    render(<TabBar page="inbox" waiting={3} admin={false} connected onSignOut={out} />);
    const bar = screen.getByRole("navigation", { name: "Pages" });
    expect(within(bar).getByRole("link", { name: /Inbox/ }).getAttribute("aria-current")).toBe("page");
    expect(within(bar).getByLabelText("3 waiting")).toBeTruthy();
    fireEvent.click(within(bar).getByRole("button", { name: "More" }));
    const sheet = screen.getByRole("dialog", { name: "More pages" });
    expect(within(sheet).getAllByRole("link").map((a) => a.textContent)).toEqual(["Usage", "Containers", "MCP", "Teams", "Artifacts", "Channels"]);
    fireEvent.click(within(sheet).getByRole("button", { name: "Sign out" }));
    expect(out).toHaveBeenCalled();
  });
  it("lists the admin pages for admins and marks More when one of its pages is open", () => {
    render(<TabBar page="settings" waiting={0} admin connected={false} onSignOut={() => {}} />);
    expect(screen.getByRole("button", { name: "More" }).getAttribute("aria-current")).toBe("page");
    expect(screen.getByRole("link", { name: "Settings", hidden: true }).getAttribute("aria-current")).toBe("page");
    expect(screen.getByText("Not connected", { hidden: true })).toBeTruthy();
  });
});
