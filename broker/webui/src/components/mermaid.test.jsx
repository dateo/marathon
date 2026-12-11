import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, fireEvent } from "@testing-library/react";

vi.mock("mermaid", () => ({ default: {
  initialize: vi.fn(),
  render: vi.fn(async (id, code) => {
    if (code.includes("oops")) throw new Error("Parse error on line 2:\n...");
    return { svg: '<svg id="x" width="100%" viewBox="0 0 120.5 40" style="max-width: 120px;"><text>A</text></svg>' };
  }),
} }));
HTMLDialogElement.prototype.showModal ||= function showModal() { this.open = true; };
HTMLDialogElement.prototype.close ||= function close() { this.open = false; };
const { Markdown } = await import("@/components/markdown");
const { sized } = await import("@/components/mermaid");

afterEach(cleanup);

describe("Mermaid in Markdown", () => {
  it("draws a mermaid fence as a diagram, with its source a click away", async () => {
    render(<Markdown text={"Flow:\n\n```mermaid\nflowchart LR\n  A --> B\n```"} />);
    const img = await screen.findByRole("img", { name: "Diagram" });
    expect(img.getAttribute("src")).toMatch(/^data:image\/svg\+xml;charset=utf-8,/);
    expect(decodeURIComponent(img.getAttribute("src"))).toContain('width="121" height="40"');
    fireEvent.click(screen.getByRole("button", { name: "Show the source" }));
    expect(screen.getByText(/A --> B/)).toBeTruthy();
  });

  it("opens a diagram full screen, to zoom", async () => {
    render(<Markdown text={"```mermaid\nflowchart LR\n  A --> B\n```"} />);
    await screen.findByRole("img", { name: "Diagram" });
    fireEvent.click(screen.getByRole("button", { name: "Full screen" }));
    const dialog = document.querySelector("dialog");
    const big = dialog.querySelector("img");
    Object.defineProperty(big, "naturalWidth", { value: 121 });
    Object.defineProperty(big, "naturalHeight", { value: 40 });
    fireEvent.load(big);
    fireEvent.click(screen.getByRole("button", { name: "Actual size" }));
    expect(big.style.width).toBe("121px");
    fireEvent.click(screen.getByRole("button", { name: "Zoom in" }));
    expect(big.style.width).toBe("151.25px");
    expect(screen.getByText("125%")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(dialog.querySelector("img")).toBeNull();
  });

  it("shows a diagram that does not parse as code, with the reason", async () => {
    render(<Markdown text={"```mermaid\nflowchart LR\n  oops\n```"} />);
    expect(await screen.findByText("The diagram could not be drawn: Parse error on line 2:")).toBeTruthy();
    expect(screen.queryByRole("img", { name: "Diagram" })).toBeNull();
  });

  it("gives an SVG its viewBox size", () => {
    expect(sized('<svg width="100%" viewBox="0 0 10 20">')).toBe('<svg width="10" height="20" viewBox="0 0 10 20">');
  });
});
