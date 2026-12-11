import { describe, it, expect } from "vitest";
import { gestureGate, pasteLines, sanitizePaste } from "@/lib/termpaste";

describe("sanitizePaste", () => {
  it("removes every ESC, so an embedded end-of-paste cannot close the bracket", () => {
    expect(sanitizePaste("a\x1b[201~b\x1b]52;c;eA==\x07")).toBe("a[201~b]52;c;eA==");
  });
  it("keeps tab, newline and carriage return and printable text, Unicode included", () => {
    expect(sanitizePaste("x\ty\r\nz é 你好 🙂")).toBe("x\ty\r\nz é 你好 🙂");
  });
  it("drops the other C0 controls, DEL and the C1 range (CSI \\x9b, ST \\x9c)", () => {
    const c0 = Array.from({ length: 32 }, (_, i) => String.fromCharCode(i)).join("");
    const c1 = Array.from({ length: 32 }, (_, i) => String.fromCharCode(0x80 + i)).join("");
    expect(sanitizePaste(`${c0}\x7f${c1}ok\xa0`)).toBe("\t\n\rok\xa0");
  });
  it("takes null and undefined as empty", () => {
    expect(sanitizePaste(undefined)).toBe("");
    expect(sanitizePaste(null)).toBe("");
  });
});

describe("pasteLines", () => {
  it("counts lines, one trailing line break not counting", () => {
    expect(pasteLines("git status")).toBe(1);
    expect(pasteLines("git status\n")).toBe(1);
    expect(pasteLines("a\nb")).toBe(2);
    expect(pasteLines("a\r\nb\rc\n")).toBe(3);
    expect(pasteLines("a\n\n")).toBe(2);
  });
});

describe("gestureGate", () => {
  it("is open within the window after a user action and closed before any or after it", () => {
    let t = 1000;
    const g = gestureGate(2000, () => t);
    expect(g.recent()).toBe(false);
    g.mark();
    t += 2000;
    expect(g.recent()).toBe(true);
    t += 1;
    expect(g.recent()).toBe(false);
  });
});
