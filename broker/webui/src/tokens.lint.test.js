import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

// The dateo tokens are the only source of stacking, motion, type and colour
// (index.css maps them into the Tailwind theme). These patterns are the raw
// values that bypass them; each message names the token to use instead.
// Touch sizes too: a coarse pointer's target is target-touch (Mobile 4.1).
const RULES = [
  [/(?<![\w-])z-(\d|\[)/, "a raw z-index: use z-sticky, z-frame, z-topbar, z-sheet, z-overlay, z-popover or z-toast"],
  [/(?<![\w-])duration-\d/, "a raw duration: use duration-in, -out, -press, -panel, -slide or -change"],
  [/(?<![\w-])ease-\[/, "a raw easing: use ease-ui"],
  [/(?<![\w-])text-\[\d+(\.\d+)?(px|rem|em)\]/, "a raw font size: use text-page-title, -section, -object, -kpi, -body, -table, -label, -caption or -data"],
  [/(?<![\w-])(bg|text|border|outline|ring|fill|stroke)-(black|white)\b/, "black or white: use a token (bg-scrim, bg-figure-ground, bg-qr-ground, border-nav-line, …)"],
  [/(?<![\w-])(bg|text|border|outline|ring|fill|stroke)-\[#/, "a hex colour: use a colour token"],
  [/(?<![\w-])pointer-coarse:(min-|max-)?(h|w|size)-(\d|\[)/, "a raw touch size: on a coarse pointer use target-touch (min-h-target-touch, size-target-touch), row-h-touch, or touch-hit for a control drawn smaller"],
  [/style=\{\{\s*background:\s*`var\(--chart-/, "a hand-drawn agent swatch: use AgentSwatch (components/ui/agent-swatch.jsx)"],
  [/(?<![\w-])outline-(brand|surface)\b/, "a focus ring colour: every :focus-visible gets the focus token (index.css); a group uses focus-within:focus-ring"],
];

// vitest runs in broker/webui (jsdom gives import.meta.url an http address).
const SRC = join(process.cwd(), "src");

function sources(dir) {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    const p = join(dir, e.name);
    if (e.isDirectory()) return sources(p);
    return /\.(jsx?|tsx?)$/.test(e.name) && !/\.test\./.test(e.name) ? [p] : [];
  });
}

function violations(text) {
  const out = [];
  text.split("\n").forEach((line, i) => {
    for (const [re, why] of RULES) if (re.test(line)) out.push(`${i + 1}: ${why}\n    ${line.trim().slice(0, 160)}`);
  });
  return out;
}

describe("design tokens", () => {
  it("catches the raw values it is meant to catch", () => {
    for (const bad of ["z-30", "max-lg:z-40", "z-[1]", "duration-150", "text-[12.5px]", "bg-black/30", "border-white/10", "text-[#e6edf3]", "focus-visible:outline-brand", "pointer-coarse:min-h-10", "pointer-coarse:size-11", "pointer-coarse:h-[40px]", 'i style={{ background: `var(--chart-${n})` }}']) {
      expect(violations(`<div className="${bad}" />`), bad).toHaveLength(1);
    }
    for (const ok of ["z-sheet", "duration-in", "text-caption", "bg-scrim", "size-10", "border-nav-line", "outline-2", "pointer-coarse:min-h-target-touch", "pointer-coarse:size-target-touch", "pointer-coarse:min-h-row-h-touch"]) {
      expect(violations(`<div className="${ok}" />`), ok).toEqual([]);
    }
  });

  it("no source file uses raw stacking, motion, type or colour values", () => {
    const found = sources(SRC).flatMap((f) => violations(readFileSync(f, "utf8")).map((v) => `${relative(SRC, f)}:${v}`));
    expect(found, found.join("\n")).toEqual([]);
  });
});
