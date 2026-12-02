import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, fireEvent, within } from "@testing-library/react";

let chat = { entries: [] };
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path) => (path.startsWith("/api/chat?") ? { cursor: 10, size: 10, more: false, reset: false, ...chat } : {})),
}));
const { BrowserBar, browserState, ChatImages, imageURL } = await import("@/components/chatmedia");
const { ChatPage } = await import("@/pages/Chat");

// Pictures in the chat (screenshots of tools, pasted pictures) and the bar
// that shows a session's browser while it uses one.

HTMLDialogElement.prototype.showModal ||= function showModal() { this.open = true; };
HTMLDialogElement.prototype.close ||= function close() { this.open = false; };
afterEach(cleanup);

const SID = "0b9c1f6e-1111-4222-8333-444455556666";
const now = Date.parse("2026-12-02T12:00:00Z");
const at = (min) => new Date(now - min * 60000).toISOString();
const shot = (ref) => ({ ref, type: "image/png", bytes: 1200 });

const browsing = [
  { id: "u1", kind: "user", ts: at(12), text: "Check the login page" },
  { id: "t1", kind: "tool", ts: at(11), name: "mcp__playwright__browser_navigate", title: "Used browser navigate (playwright)", detail: '{"url":"http://claude-2:5173/login"}' },
  { id: "r1", kind: "result", ts: at(11), tool: "t1", text: "", lines: 0, page: { url: "http://claude-2:5173/login", title: "Sign in" } },
  { id: "t2", kind: "tool", ts: at(2), name: "mcp__playwright__browser_take_screenshot", title: "Used browser take screenshot (playwright)", detail: "{}" },
  { id: "r2", kind: "result", ts: at(2), tool: "t2", text: "", lines: 0, images: [shot("100/0/1")] },
  { id: "t3", kind: "tool", ts: at(1), name: "mcp__playwright__browser_click", title: "Used browser click (playwright)", detail: '{"element":"Sign in"}' },
];

describe("browserState", () => {
  it("knows the page, the latest screenshot and whether a step runs", () => {
    const s = browserState(browsing);
    expect(s.page).toEqual({ url: "http://claude-2:5173/login", title: "Sign in" });
    expect(s.shot.ref).toBe("100/0/1");
    expect(s.running).toBe(true);
    expect(s.closed).toBe(false);
    expect(s.tool).toBe("playwright");
    expect(s.steps).toBe(3);
  });
  it("takes the page from a navigation without a report, and sees a closed browser", () => {
    const s = browserState([
      { id: "t1", kind: "tool", name: "mcp__chrome-devtools__navigate_page", title: "Navigate", detail: '{"url":"https://example.org"}' },
      { id: "r1", kind: "result", tool: "t1", text: "" },
      { id: "t2", kind: "tool", name: "mcp__chrome-devtools__close_page", title: "Close" },
      { id: "r2", kind: "result", tool: "t2", text: "" },
    ]);
    expect(s.page.url).toBe("https://example.org");
    expect(s.closed).toBe(true);
    expect(s.tool).toBe("chrome-devtools");
    expect(browserState([{ id: "t", kind: "tool", name: "Bash", title: "Ran" }])).toBeNull();
  });
});

describe("BrowserBar", () => {
  it("shows the page and the latest screenshot while the browser works", () => {
    render(<BrowserBar agent="claude-2" session={SID} state={browserState(browsing)} live now={now} />);
    const bar = screen.getByRole("region", { name: "Browser in use" });
    expect(within(bar).getByText("Playwright at work")).toBeTruthy();
    expect(within(bar).getByText(/Sign in · http:\/\/claude-2:5173\/login/)).toBeTruthy();
    const thumb = within(bar).getByRole("button", { name: /Latest screenshot/ });
    expect(thumb.querySelector("img").getAttribute("src")).toBe(imageURL("claude-2", SID, "100/0/1"));
    fireEvent.click(thumb);
    expect(screen.getByRole("dialog", { name: "Latest screenshot of the browser" }).open).toBe(true);
  });
  it("is gone when the browser was closed, has been idle for ten minutes, or the session ended", () => {
    const idle = browserState(browsing.concat([{ id: "r3", kind: "result", ts: at(1), tool: "t3", text: "" }]));
    const { container, rerender } = render(<BrowserBar agent="a" session={SID} state={idle} live now={now} />);
    expect(screen.getByText("Playwright open")).toBeTruthy();
    rerender(<BrowserBar agent="a" session={SID} state={idle} live now={now + 11 * 60000} />);
    expect(container.textContent).toBe("");
    rerender(<BrowserBar agent="a" session={SID} state={browserState(browsing)} live={false} now={now} />);
    expect(container.textContent).toBe("");
  });
});

describe("ChatImages", () => {
  it("shows each picture small, and large on a click", () => {
    render(<ChatImages agent="claude-1" session={SID} images={[{ ...shot("5/0/1"), caption: "Took a screenshot" }, shot("9/1")]} />);
    const thumbs = screen.getAllByRole("button");
    expect(thumbs).toHaveLength(2);
    expect(thumbs[1].querySelector("img").getAttribute("src")).toBe("/api/chat/image?agent=claude-1&session=" + SID + "&ref=9%2F1");
    expect(thumbs[0].querySelector("img").getAttribute("loading")).toBe("lazy");
    fireEvent.click(thumbs[0]);
    const dialog = screen.getByRole("dialog", { name: "Screenshot: Took a screenshot" });
    expect(within(dialog).getByRole("link", { name: "Download" }).getAttribute("href")).toContain("ref=5%2F0%2F1");
    fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("dialog")).toBeNull();
  });
  it("says so when a picture cannot be loaded (an older relay)", () => {
    render(<ChatImages agent="claude-1" session={SID} images={[shot("5/0/1")]} />);
    fireEvent.error(screen.getByRole("img"));
    expect(screen.getByText("Not available")).toBeTruthy();
  });
});

describe("ChatPage", () => {
  it("shows a step's screenshot without opening the steps, and pictures you pasted", async () => {
    chat = { entries: [
      { id: "u1", kind: "user", ts: at(3), text: "", images: [shot("1/1")] },
      { id: "t1", kind: "tool", ts: at(2), name: "mcp__qemu__vm_screenshot", title: "Used vm screenshot (qemu)", detail: "{}" },
      { id: "r1", kind: "result", ts: at(2), tool: "t1", text: "Screen of smoke", lines: 1, images: [shot("50/0/0")] },
      { id: "x1", kind: "text", ts: at(1), text: "The VM shows the UEFI shell." },
    ] };
    render(<ChatPage agent="claude-2" session={SID} activity={{ agents: [] }} inbox={[]} onSignedOut={() => {}} />);
    expect(await screen.findByText("The VM shows the UEFI shell.")).toBeTruthy();
    expect(screen.getAllByRole("button", { name: /Used vm screenshot/ }).find((b) => b.hasAttribute("aria-expanded")).getAttribute("aria-expanded")).toBe("false");
    expect(screen.getByRole("img", { name: "Screenshot: Used vm screenshot (qemu)" }).getAttribute("src")).toContain("ref=50%2F0%2F0");
    expect(screen.getByRole("img", { name: "Your picture" }).getAttribute("src")).toContain("ref=1%2F1");
    // An ended session shows no browser bar.
    expect(screen.queryByRole("region", { name: "Browser in use" })).toBeNull();
  });
});
