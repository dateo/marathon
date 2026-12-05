import { describe, it, expect, afterEach, vi } from "vitest";
import { copyText } from "@/lib/clipboard";

// The web UI runs over plain http on the WireGuard address: no Clipboard
// API there (secure contexts only), so copying falls back to execCommand.

// jsdom has no isSecureContext: define it per test.
const secure = (on) => Object.defineProperty(window, "isSecureContext", { value: on, configurable: true });

afterEach(() => { vi.restoreAllMocks(); delete navigator.clipboard; delete window.isSecureContext; });

describe("copyText", () => {
  it("gives the focus back after the textarea fallback (the terminal keeps the keys)", async () => {
    secure(false);
    document.execCommand = vi.fn(() => true);
    // As in Chromium (checked): select() moves the focus into the copy textarea.
    const select = HTMLTextAreaElement.prototype.select;
    vi.spyOn(HTMLTextAreaElement.prototype, "select").mockImplementation(function () { this.focus(); select.call(this); });
    const term = document.createElement("textarea"); // xterm's hidden input
    document.body.appendChild(term);
    term.focus();
    expect(await copyText("hello")).toBe(true);
    expect(document.activeElement).toBe(term);
    expect(document.querySelector("[data-copy]")).toBeNull();
    term.remove();
  });
  it("uses the Clipboard API where the page may", async () => {
    const writeText = vi.fn(async () => {});
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    secure(true);
    expect(await copyText("hello")).toBe(true);
    expect(writeText).toHaveBeenCalledWith("hello");
  });
  it("falls back to execCommand over plain http", async () => {
    secure(false);
    document.execCommand = vi.fn(() => true);
    expect(await copyText("hello")).toBe(true);
    expect(document.execCommand).toHaveBeenCalledWith("copy");
    expect(document.querySelector("textarea[data-copy]")).toBeNull(); // cleaned up
  });
});
