import { readFileSync, readdirSync } from "node:fs";
import { createRequire } from "node:module";
import { dirname, join } from "node:path";
import { describe, expect, it, vi } from "vitest";

// The web app manifest (Mobile 6): colours from the tokens, the kit's icons at
// the sizes it names, linked from the page. And the service worker caches
// nothing: it has no fetch handler.

const ROOT = process.cwd(); // broker/webui
const PUBLIC = join(ROOT, "public");
const manifest = JSON.parse(readFileSync(join(PUBLIC, "manifest.webmanifest"), "utf8"));

// The light theme's value of a token in @dateo/tokens.
function lightToken(name) {
  const css = readFileSync(join(dirname(createRequire(import.meta.url).resolve("@dateo/tokens/tokens.css")), "tokens.css"), "utf8");
  const light = css.slice(0, css.indexOf('[data-theme="dark"]'));
  return new RegExp(`--${name}:\\s*([^;]+);`).exec(light)[1].trim();
}

// A PNG's width and height from its IHDR chunk.
function pngSize(path) {
  const b = readFileSync(path);
  return `${b.readUInt32BE(16)}x${b.readUInt32BE(20)}`;
}

describe("web app manifest", () => {
  it("names the app, starts at the root and stands alone", () => {
    expect(manifest).toMatchObject({ name: "marathon", short_name: "marathon", start_url: "/", scope: "/", display: "standalone" });
  });
  it("takes theme_color from nav-bg and background_color from bg-page (light)", () => {
    expect(manifest.theme_color).toBe(lightToken("nav-bg"));
    expect(manifest.background_color).toBe(lightToken("bg-page"));
  });
  it("has the kit's 192 and 512 icons and a 512 maskable one, at their real sizes", () => {
    const by = manifest.icons.map((i) => `${i.sizes} ${i.purpose}`);
    expect(by).toEqual(expect.arrayContaining(["192x192 any", "512x512 any", "512x512 maskable"]));
    for (const icon of manifest.icons) {
      expect(icon.type).toBe("image/png");
      expect(pngSize(join(PUBLIC, icon.src)), icon.src).toBe(icon.sizes);
    }
  });
  it("is linked from the web UI's page", () => {
    expect(readFileSync(join(ROOT, "index.html"), "utf8")).toContain('<link rel="manifest" href="/manifest.webmanifest">');
  });
});

describe("service worker", () => {
  const sw = readFileSync(join(PUBLIC, "sw.js"), "utf8");
  it("handles push and notificationclick, and never fetch (no offline cache)", () => {
    expect(sw).toMatch(/addEventListener\("push"/);
    expect(sw).toMatch(/addEventListener\("notificationclick"/);
    expect(sw).not.toMatch(/"fetch"|caches\./);
  });
  it("sits at the root, so its scope is the whole web UI", () => {
    expect(readdirSync(PUBLIC)).toContain("sw.js");
  });

  // Runs sw.js against a fake worker scope and fires pushsubscriptionchange.
  async function subscriptionChange(event, existing = null) {
    const on = {}, calls = [];
    const fresh = { toJSON: () => ({ endpoint: "https://fcm.googleapis.com/fcm/send/new", keys: { p256dh: "p", auth: "a" } }) };
    const pushManager = { getSubscription: async () => existing, subscribe: vi.fn(async () => fresh) };
    const self = { addEventListener: (type, fn) => { on[type] = fn; }, registration: { pushManager } };
    const fetch = async (path, opts = {}) => {
      calls.push({ path, opts });
      return { ok: true, json: async () => ({ enabled: true, publicKey: "BAEC" }) };
    };
    new Function("self", "fetch", "atob", sw)(self, fetch, atob);
    let done;
    on.pushsubscriptionchange({ ...event, waitUntil: (p) => { done = p; } });
    await done;
    return { calls, pushManager };
  }

  it("re-subscribes on pushsubscriptionchange with the stack's key and tells the broker, same-origin JSON", async () => {
    const { calls, pushManager } = await subscriptionChange({ oldSubscription: { endpoint: "https://fcm.googleapis.com/fcm/send/old" } });
    expect(pushManager.subscribe).toHaveBeenCalledWith({ userVisibleOnly: true, applicationServerKey: Uint8Array.from([4, 1, 2]) });
    expect(calls.map((c) => c.path)).toEqual(["/api/webpush", "/api/webpush/subscribe"]);
    const post = calls[1].opts;
    expect(post).toMatchObject({ method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" } });
    expect(JSON.parse(post.body)).toEqual({ endpoint: "https://fcm.googleapis.com/fcm/send/new", keys: { p256dh: "p", auth: "a" },
      oldEndpoint: "https://fcm.googleapis.com/fcm/send/old" });
  });
  it("uses the browser's new subscription when it hands one over", async () => {
    const given = { toJSON: () => ({ endpoint: "https://updates.push.services.mozilla.com/wpush/v2/x" }) };
    const { calls, pushManager } = await subscriptionChange({ newSubscription: given });
    expect(pushManager.subscribe).not.toHaveBeenCalled();
    expect(JSON.parse(calls[1].opts.body)).toEqual({ endpoint: "https://updates.push.services.mozilla.com/wpush/v2/x", oldEndpoint: "" });
  });
});
