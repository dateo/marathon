import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, fireEvent, waitFor } from "@testing-library/react";

const calls = [];
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path, body) => {
    calls.push(body ? [path, body] : path);
    if (path === "/api/live/join/layouts") return { layouts: [{ id: "en-US", name: "US (en-US)" }, { id: "de-DE", name: "German (de-DE)" }], default: "en-US" };
    if (path === "/api/live/join/paste") return { typed: body.text.length, skipped: "" };
    if (path.startsWith("/api/live/join/copy")) return { text: "selected" };
    return {};
  }),
}));

// noVNC stand-in: records what it was opened with and connects at once.
const opened = [];
vi.mock("@novnc/novnc", () => ({
  default: class extends EventTarget {
    constructor(target, url, opts) {
      super();
      Object.assign(this, { target, url, opts, sent: [] });
      opened.push(this);
      setTimeout(() => this.dispatchEvent(new Event("connect")), 0);
    }
    focus() {}
    disconnect() { this.gone = true; }
    sendCtrlAltDel() { this.sent.push("cad"); }
  },
}));

HTMLDialogElement.prototype.showModal ||= function showModal() { this.open = true; };
HTMLDialogElement.prototype.close ||= function close() { this.open = false; };
const { JoinScreen, joinURL, layoutKey } = await import("@/components/joinscreen");

afterEach(() => { cleanup(); calls.length = 0; opened.length = 0; localStorage.clear(); });

describe("joinURL", () => {
  it("names the VM and layout, or the session, on the page's own host", () => {
    expect(joinURL({ vm: "fw6d", layout: "de-DE" }, { protocol: "https:", host: "stack:8800" })).toBe("wss://stack:8800/api/live/join?vm=fw6d&layout=de-DE");
    expect(joinURL({ agent: "claude-1", session: "s 1" }, { protocol: "http:", host: "h" })).toBe("ws://h/api/live/join?agent=claude-1&session=s+1");
  });
});

describe("JoinScreen", () => {
  it("joins a VM in the layout kept for it, and reconnects in another one", async () => {
    localStorage.setItem(layoutKey("fw6d"), "de-DE");
    render(<JoinScreen target={{ vm: "fw6d" }} label="Screen of the VM fw6d" onLeave={() => {}} />);
    await waitFor(() => expect(opened.length).toBe(1));
    expect(opened[0].url).toContain("vm=fw6d&layout=de-DE");
    expect(opened[0].opts.wsProtocols).toEqual(["binary"]);
    expect(opened[0].scaleViewport).toBe(true);
    await screen.findByText(/joined: your mouse and keyboard go to it/);

    fireEvent.click(screen.getByText("Ctrl+Alt+Del"));
    expect(opened[0].sent).toEqual(["cad"]);

    fireEvent.change(screen.getByLabelText("Keyboard layout of the VM"), { target: { value: "en-US" } });
    await waitFor(() => expect(opened.length).toBe(2));
    expect(opened[0].gone).toBe(true);
    expect(opened[1].url).toContain("layout=en-US");
    expect(localStorage.getItem(layoutKey("fw6d"))).toBe("en-US");
    expect(screen.queryByText("Copy")).toBeNull(); // a VM screen has no selection to copy
  });

  it("pastes through a field when the clipboard cannot be read", async () => {
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { readText: () => Promise.reject(new Error("denied")), writeText: vi.fn(async () => {}) } });
    render(<JoinScreen target={{ vm: "fw6d" }} label="VM" onLeave={() => {}} />);
    await screen.findByText(/joined/);
    fireEvent.click(screen.getByText("Paste"));
    const field = await screen.findByLabelText("Text to type");
    fireEvent.change(field, { target: { value: "root\n" } });
    fireEvent.click(screen.getByText("Type it"));
    await screen.findByText("Typed 5 characters.");
    expect(calls).toContainEqual(["/api/live/join/paste", { vm: "fw6d", layout: "en-US", text: "root\n" }]);
  });

  it("copies the browser's selection to the clipboard and leaves", async () => {
    const writeText = vi.fn(async () => {});
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { readText: async () => "hi", writeText } });
    const onLeave = vi.fn();
    render(<JoinScreen target={{ agent: "claude-1", session: "s1" }} label="Browser" onLeave={onLeave} />);
    await waitFor(() => expect(opened.length).toBe(1));
    expect(opened[0].url).toContain("agent=claude-1&session=s1");
    expect(screen.queryByLabelText("Keyboard layout of the VM")).toBeNull();
    await screen.findByText(/joined/);
    fireEvent.click(screen.getByText("Copy"));
    await screen.findByText("Copied 8 characters.");
    expect(writeText).toHaveBeenCalledWith("selected");
    fireEvent.click(screen.getByText("Paste"));
    await screen.findByText("Typed 2 characters.");
    expect(calls).toContainEqual(["/api/live/join/paste", { agent: "claude-1", session: "s1", text: "hi" }]);
    fireEvent.click(screen.getByText("Leave"));
    expect(onLeave).toHaveBeenCalled();
  });
});
