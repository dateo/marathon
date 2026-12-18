import { describe, it, expect, beforeEach, afterEach, vi } from "vitest";

vi.mock("@/lib/api", async (importOriginal) => ({
  ...(await importOriginal()),
  api: vi.fn(async (path) => (path === "/api/activity"
    ? { agents: [{ agent: "claude-1", sessions: [{ pane: "%7", sessionId: "s-new" }] }] }
    : {})),
}));

const { openStarted, paintThemeColor } = await import("@/App");
const { resetHistoryForTests, trackHistory } = await import("@/lib/history");

const settle = () => new Promise((r) => setTimeout(r, 30));
const media = (phone) => {
  window.matchMedia = (q) => ({ matches: phone && /max-width: 639|pointer: coarse/.test(q), media: q, addEventListener() {}, removeEventListener() {} });
};

describe("New session on a phone (F08)", () => {
  beforeEach(async () => { resetHistoryForTests(); location.hash = "#/agents/new?agent=claude-1"; await settle(); trackHistory(); });
  afterEach(() => { delete window.matchMedia; });

  it("opens the new session's conversation, not the terminal", async () => {
    media(true);
    await openStarted({ agent: "claude-1", pane: "%7" }, "#/agents", async () => {});
    expect(location.hash).toBe("#/chat/claude-1/s-new?from=%23%2Fagents");
  });
  it("keeps the terminal on a desktop, in place of the panel", async () => {
    media(false);
    openStarted({ agent: "claude-1", pane: "%7" }, "#/agents");
    expect(location.hash).toBe("#/terminal/claude-1?pane=%257&back=%23%2Fagents");
  });
});

describe("theme-color (F22)", () => {
  const metas = () => [...document.querySelectorAll('meta[name="theme-color"]')];
  beforeEach(() => {
    document.head.innerHTML = '<meta name="theme-color" media="(max-width: 639.98px)" content="" data-ground="nav"><meta name="theme-color" content="" data-ground="page">';
  });
  it("is nav-bg under the phone's top bar and bg-page on wider screens, in each theme", () => {
    const root = document.documentElement;
    root.style.setProperty("--nav-bg", "#0f1724");
    root.style.setProperty("--bg-page", "#f4f6f9");
    paintThemeColor();
    expect(metas().map((m) => [m.getAttribute("media"), m.getAttribute("content")])).toEqual([["(max-width: 639.98px)", "#0f1724"], [null, "#f4f6f9"]]);
    root.style.setProperty("--nav-bg", "#090d15"); // dark
    root.style.setProperty("--bg-page", "#0d121c");
    paintThemeColor();
    expect(metas().map((m) => m.getAttribute("content"))).toEqual(["#090d15", "#0d121c"]);
  });
});

describe("index.html", () => {
  it("names nav-bg for phones before the page's colour, since the first theme-color that matches wins", async () => {
    const { readFileSync } = await import("node:fs");
    const html = readFileSync(`${process.cwd()}/index.html`, "utf8"); // vitest runs in broker/webui
    const tags = html.match(/<meta name="theme-color"[^>]*>/g);
    expect(tags).toHaveLength(2);
    expect(tags[0]).toMatch(/media="\(max-width: 639\.98px\)".*data-ground="nav"/);
    expect(tags[1]).toMatch(/data-ground="page"/);
  });
});
