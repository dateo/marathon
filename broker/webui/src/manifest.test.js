import { readFileSync, readdirSync } from "node:fs";
import { createRequire } from "node:module";
import { dirname, join } from "node:path";
import { describe, expect, it } from "vitest";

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
});
