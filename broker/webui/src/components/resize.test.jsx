import { describe, it, expect, afterEach } from "vitest";
import { render, screen, cleanup, fireEvent } from "@testing-library/react";
import { PaneResizer, clampWidth } from "@/components/resize";

const root = document.documentElement;
afterEach(() => { cleanup(); localStorage.clear(); root.style.removeProperty("--test-w"); });

const resizer = () => render(<PaneResizer label="Resize the panel" cssVar="--test-w" storageKey="test.w" />);

describe("clampWidth", () => {
  it("keeps the pane at least 360px wide and leaves the page at least 360px", () => {
    expect(clampWidth(100, 1600)).toBe(360);
    expect(clampWidth(700, 1600)).toBe(700);
    expect(clampWidth(1500, 1600)).toBe(1240);
  });
});

describe("PaneResizer", () => {
  it("applies the stored width on mount", () => {
    localStorage.setItem("test.w", "640");
    resizer();
    expect(root.style.getPropertyValue("--test-w")).toBe("640px");
  });
  it("leaves the stylesheet's width alone until the pane is resized", () => {
    resizer();
    expect(root.style.getPropertyValue("--test-w")).toBe("");
  });
  it("resizes with the arrow keys, remembers the width, and resets on double-click", () => {
    window.innerWidth = 1600;
    localStorage.setItem("test.w", "640");
    resizer();
    const sep = screen.getByRole("separator", { name: "Resize the panel" });
    fireEvent.keyDown(sep, { key: "ArrowLeft" }); // the pane is docked right: left makes it wider
    expect(root.style.getPropertyValue("--test-w")).toBe("672px");
    expect(localStorage.getItem("test.w")).toBe("672");
    fireEvent.keyDown(sep, { key: "ArrowRight" });
    expect(root.style.getPropertyValue("--test-w")).toBe("640px");
    fireEvent.doubleClick(sep);
    expect(root.style.getPropertyValue("--test-w")).toBe("");
    expect(localStorage.getItem("test.w")).toBeNull();
  });
});
