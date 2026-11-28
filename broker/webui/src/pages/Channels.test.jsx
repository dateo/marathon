import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, within } from "@testing-library/react";

// Channels: what phei runs (internal or external cloud) and how to add the rest.

let reply;
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async () => reply()),
}));

const { ChannelsPage } = await import("@/pages/Channels");
const { isExternal } = await import("@/lib/channels");

afterEach(cleanup);

const running = () => ({ channels: [
  { name: "inbox", capabilities: { buttons: true } },
  { name: "slack", capabilities: { threads: true } },
  { name: "futurechat", capabilities: {} },
], questionMode: "mirror" });

describe("ChannelsPage", () => {
  it("lists running channels with their reach", async () => {
    reply = running;
    render(<ChannelsPage onSignedOut={() => {}} />);
    const row = async (name) => (await screen.findByText(name, { selector: "[data-channel]" })).closest("[data-row]");
    expect(within(await row("inbox")).getByText("internal")).toBeTruthy();
    expect(within(await row("slack")).getByText("external cloud")).toBeTruthy();
    expect(within(await row("futurechat")).getByText("unknown")).toBeTruthy();
    expect(screen.getByText("mirror")).toBeTruthy();
  });

  it("offers how-to only for channels not running", async () => {
    reply = running;
    render(<ChannelsPage onSignedOut={() => {}} />);
    await screen.findByText("inbox", { selector: "[data-channel]" });
    const cards = screen.getAllByTestId("howto").map((c) => c.dataset.driver);
    expect(cards.sort()).toEqual(["mail", "matrix", "microsoft", "rocketchat", "signal", "whatsapp"]);
    for (const c of screen.getAllByTestId("howto")) {
      const link = within(c).getByRole("link", { name: /phei docs/ });
      expect(link.getAttribute("href")).toMatch(new RegExp(`docs/${c.dataset.driver}\\.md$`));
    }
  });

  it("explains when phei is unreachable", async () => {
    reply = () => { throw new Error("phei: connection refused"); };
    render(<ChannelsPage onSignedOut={() => {}} />);
    expect(await screen.findByText(/phei: connection refused/)).toBeTruthy();
    expect(screen.queryByText(/No channels/)).toBeNull();
  });
});

describe("isExternal", () => {
  it("knows which channels are external clouds", () => {
    for (const n of ["microsoft", "slack", "signal", "whatsapp"]) expect(isExternal(n)).toBe(true);
    for (const n of ["inbox", "log", "mail", "matrix", "rocketchat"]) expect(isExternal(n)).toBe(false);
    expect(isExternal("futurechat")).toBeNull();
  });
});
