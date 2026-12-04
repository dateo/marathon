import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, within, fireEvent, waitFor } from "@testing-library/react";

// Artifacts: the library of every account's claude.ai artifacts.

const calls = [];
let replies;
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path, body, method) => { calls.push([method || (body ? "POST" : "GET"), path, body]); return replies[path]?.(body); }),
}));
const toasts = [];
vi.mock("@/components/common", async (orig) => ({ ...(await orig()), toast: (t) => toasts.push(t) }));

const { ArtifactsPage } = await import("@/pages/Artifacts");

HTMLDialogElement.prototype.showModal ||= function showModal() { this.open = true; };
HTMLDialogElement.prototype.close ||= function close() { this.open = false; };

afterEach(() => { cleanup(); calls.length = 0; toasts.length = 0; });

const now = new Date().toISOString();
const library = () => ({
  artifacts: [
    { slug: "a1", title: "Q3 plan", account: "bob@example.org", agent: "claude-2", updated: now, version: "v2", contentVersion: "v1", files: [{ path: "index.html", bytes: 9 }] },
    { slug: "b2", title: "Release notes", account: "alice@example.org", agent: "claude-3", updated: now, version: "v1", contentVersion: "v1", files: [{ path: "index.html", bytes: 9 }] },
    { slug: "c3", title: "Listed only", account: "alice@example.org", agent: "claude-3", updated: now, files: [] },
  ],
  agents: [{ agent: "claude-2", account: "bob@example.org", ready: true }, { agent: "claude-3", account: "alice@example.org", ready: false }],
});

describe("ArtifactsPage", () => {
  it("lists the artifacts of all accounts with the state of their copy, and filters", async () => {
    replies = { "/api/artifacts": library };
    render(<ArtifactsPage slug="" admin={false} onSignedOut={() => {}} />);
    const row = (await screen.findByText("Q3 plan")).closest("[data-row]");
    expect(row.getAttribute("href")).toBe("#/artifacts/a1");
    expect(within(row).getByText("outdated")).toBeTruthy();
    expect(within(row).getByText("bob@example.org")).toBeTruthy();
    expect(within(screen.getByText("Release notes").closest("[data-row]")).getByText("current")).toBeTruthy();
    expect(within(screen.getByText("Listed only").closest("[data-row]")).getByText("link only")).toBeTruthy();
    expect(screen.getByText(/3 artifacts from 2 accounts/)).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Filter artifacts"), { target: { value: "alice" } });
    expect([...document.querySelectorAll("[data-row]")].map((r) => r.dataset.slug)).toEqual(["b2", "c3"]);
  });

  it("adds an account's older artifacts after asking", async () => {
    replies = { "/api/artifacts": library, "/api/artifacts/import": () => ({ ok: true }) };
    render(<ArtifactsPage slug="" admin={false} onSignedOut={() => {}} />);
    const bob = (await screen.findByText("Add older artifacts")) && document.querySelector('[data-agent="claude-2"]');
    expect(within(document.querySelector('[data-agent="claude-3"]')).getByRole("button").disabled).toBe(true);
    fireEvent.click(within(bob).getByRole("button", { name: "Add its artifacts" }));
    fireEvent.click(await screen.findByRole("button", { name: "Start the session", hidden: true }));
    await waitFor(() => expect(calls).toContainEqual(["POST", "/api/artifacts/import", { agent: "claude-2" }]));
    await waitFor(() => expect(toasts[0]).toMatch(/claude-2 is reading/));
  });

  it("shows one artifact in a sandboxed frame, with its history; admins may remove the copy", async () => {
    replies = { "/api/artifacts/a1": () => ({
      artifact: { ...library().artifacts[0], url: "https://claude.ai/artifact/a1",
        history: [{ at: now, agent: "claude-2", account: "bob@example.org", action: "published", version: "v1" }] },
      view: "/artifact-view/tok/index.html" }) };
    const { unmount } = render(<ArtifactsPage slug="a1" admin={false} onSignedOut={() => {}} />);
    const frame = await screen.findByTitle("Q3 plan");
    expect(frame.getAttribute("src")).toBe("/artifact-view/tok/index.html");
    expect(frame.getAttribute("sandbox")).not.toMatch(/allow-same-origin/);
    expect(screen.getByRole("link", { name: /On claude.ai/ }).getAttribute("href")).toBe("https://claude.ai/artifact/a1");
    expect(within(document.querySelector("[data-history]")).getByText("published")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /Remove the copy/ })).toBeNull();
    unmount();

    render(<ArtifactsPage slug="a1" admin onSignedOut={() => {}} />);
    fireEvent.click(await screen.findByRole("button", { name: /Remove the copy/ }));
    fireEvent.click(await screen.findByRole("button", { name: "Remove", hidden: true }));
    await waitFor(() => expect(calls).toContainEqual(["DELETE", "/api/artifacts/a1", undefined]));
    expect(location.hash).toBe("#/artifacts");
  });
});
