import { describe, it, expect, afterEach } from "vitest";
import { render, screen, cleanup, act } from "@testing-library/react";
import { InboxPage } from "@/pages/Inbox";
import { setConnected } from "@/lib/connection";

afterEach(() => { cleanup(); act(() => setConnected(true)); });

const now = new Date().toISOString();
const items = [
  { id: "1", kind: "permission", agent: "claude-1", sessionId: "s1", sessionTitle: "Checkout payment retries", cwd: "/w/shop-api", created: now, summary: "Bash · go test ./..." },
  { id: "2", kind: "idle", agent: "claude-2", sessionId: "s2", cwd: "/w/shop-web", created: now, summary: "Done" },
];

describe("InboxPage", () => {
  it("names each request's session in its column and under the request (the card's line)", () => {
    render(<InboxPage items={items} updated={new Date()} openId="" panelOpen={false} />);
    const cells = [...document.querySelectorAll("[data-session]")].map((c) => c.textContent);
    expect(cells).toEqual(["Checkout payment retries", "–"]);
    expect([...document.querySelectorAll("[data-session-under]")].map((c) => c.textContent)).toEqual(["Checkout payment retries"]);
    expect(screen.getByRole("columnheader", { name: "Session" }).className).toContain("max-lg:hidden");
  });

  it("moves the session under the request beside an open flyout", () => {
    render(<InboxPage items={items} updated={new Date()} openId="1" panelOpen />);
    expect(screen.getByRole("columnheader", { name: "Session", hidden: true }).className).toContain("hidden");
    expect(document.querySelector("[data-session-under]").className).not.toContain("lg:hidden");
  });

  it("says how old the list is only while it is stale", () => {
    render(<InboxPage items={items} updated={new Date()} openId="" panelOpen={false} />);
    expect(screen.queryByText(/Updated|Last updated/)).toBeNull();
    act(() => setConnected(false));
    expect(screen.getByText(/Last updated .* · Not connected/)).toBeTruthy();
  });
});
