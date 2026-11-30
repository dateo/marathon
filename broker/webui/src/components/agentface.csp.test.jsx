import { describe, it, expect, afterEach } from "vitest";
import { render, cleanup } from "@testing-library/react";
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { AgentFace } from "@/components/agentface";

// The broker's CSP allows inline styles only by hash (broker/web.go). BoopFace
// draws with fixed <style> blocks in its shadow DOM: each must be allowed, or
// the browser drops it and the face has no size. A boopface update that changes
// them fails here instead of on the page.
afterEach(cleanup);

const hashOf = (text) => `'sha256-${createHash("sha256").update(text, "utf8").digest("base64")}'`;

describe("AgentFace and the CSP", () => {
  it("every style BoopFace adds is allowed by the broker's CSP", async () => {
    const { container } = render(<AgentFace mood="working" color="#123456" />);
    await new Promise((r) => setTimeout(r, 50));
    const el = container.querySelector("boop-face");
    const styles = [...el.shadowRoot.querySelectorAll("style")].map((s) => s.textContent);
    expect(styles.length).toBeGreaterThan(0);
    const webGo = readFileSync(`${process.cwd()}/../web.go`, "utf8") // vitest runs in broker/webui;
    const missing = styles.map(hashOf).filter((h) => !webGo.includes(h));
    expect(missing).toEqual([]);
  });

  it("BoopFace's eye mask and an empty block are allowed too", () => {
    // jsdom never builds BoopFace's eye parts; boopface-eye-color.js adds them.
    const src = readFileSync(`${process.cwd()}/node_modules/boopface/src/boopface-eye-color.js`, "utf8");
    expect(src).toContain("style: 'mask-type:luminance'");
    const webGo = readFileSync(`${process.cwd()}/../web.go`, "utf8");
    expect(["mask-type:luminance", ""].map(hashOf).filter((h) => !webGo.includes(h))).toEqual([]);
    expect(webGo).toContain("'unsafe-hashes'"); // the mask is a style attribute
  });
});
