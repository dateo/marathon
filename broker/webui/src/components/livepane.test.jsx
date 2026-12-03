import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, fireEvent, within } from "@testing-library/react";

const calls = [];
let browserInfo = { live: false };
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path) => {
    calls.push(path);
    if (path.startsWith("/api/live/browser")) return browserInfo;
    if (path === "/api/live/vm/vms") return { vms: [{ name: "fw6d", running: true }, { name: "other", running: true }, { name: "old", running: false }] };
    if (path.startsWith("/api/live/vm/console")) return { text: "testudo login: " };
    return {};
  }),
}));
const { LivePane, livePaneTab } = await import("@/components/livepane");

afterEach(() => { cleanup(); calls.length = 0; });

const entries = [
  { kind: "tool", id: "a", name: "Edit", detail: JSON.stringify({ file_path: "/w/app/src/main.go" }), ts: "2026-12-03T09:00:00Z" },
  { kind: "tool", id: "d", name: "mcp__playwright__browser_navigate", detail: JSON.stringify({ url: "https://example.org" }), ts: "2026-12-03T09:01:00Z", title: "Opened example.org" },
  { kind: "result", tool: "d", ts: "2026-12-03T09:01:02Z", page: { url: "https://example.org/", title: "Example" }, images: [{ ref: "s1" }] },
  { kind: "tool", id: "e", name: "mcp__qemu__vm_start", detail: JSON.stringify({ name: "fw6d" }), ts: "2026-12-03T09:02:00Z" },
];

describe("LivePane", () => {
  it("opens on a running VM, lists the session's VM first and shows its console", async () => {
    render(<LivePane agent="claude-1" session="s" entries={entries} live cwd="/w/app" onClose={() => {}} />);
    expect(screen.getByRole("tab", { name: /VM/ }).getAttribute("aria-selected")).toBe("true");
    const group = await screen.findByRole("group", { name: "VMs" });
    expect(within(group).getAllByRole("button").map((b) => b.textContent)).toEqual(["fw6d", "other (other session)"]);
    expect(await screen.findByText("testudo login:")).toBeTruthy();
    expect(calls).toContain("/api/live/vm/console?name=fw6d&bytes=8192");
  });

  it("shows the browser live when the broker sees one, and the screenshots taken", async () => {
    browserInfo = { live: true, backend: "playwright" };
    render(<LivePane agent="claude-1" session="s" entries={entries} live cwd="/w/app" onClose={() => {}} />);
    fireEvent.click(screen.getByRole("tab", { name: /Browser/ }));
    expect(await screen.findByText(/Playwright, live/)).toBeTruthy();
    expect(screen.getByText("1 / 1")).toBeTruthy();
    expect(screen.getByText(/Example · https:\/\/example.org\//)).toBeTruthy();
    browserInfo = { live: false };
  });

  it("lists the session's pictures, files, pages and VMs", () => {
    render(<LivePane agent="claude-1" session="s" entries={entries} live cwd="/w/app" onClose={() => {}} />);
    fireEvent.click(screen.getByRole("tab", { name: /Session/ }));
    expect(screen.getByRole("button", { name: "Show large: Opened example.org" })).toBeTruthy();
    expect(screen.getByText("src")).toBeTruthy(); // relative to the session's folder
    expect(screen.getByText("main.go")).toBeTruthy();
    expect(screen.getByText("edited")).toBeTruthy();
    expect(screen.getByText("fw6d")).toBeTruthy();
  });

  it("picks the first tab by what the session did", () => {
    expect(livePaneTab({ vms: [], shots: [], pages: [] })).toBe("session");
    expect(livePaneTab({ vms: [{ ended: true }], shots: [{}], pages: [] })).toBe("browser");
  });
});
