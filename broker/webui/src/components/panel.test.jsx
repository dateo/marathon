import { describe, it, expect, afterEach } from "vitest";
import { render, cleanup } from "@testing-library/react";
import { SidePanel } from "@/components/panel";

afterEach(cleanup);

// The panel focuses its title when it opens or shows another item, not on every
// render: a title that is an element (the rename field) is new each time.
describe("SidePanel focus", () => {
  it("a re-render with an element title keeps focus where the user is", () => {
    const title = () => <span>Fix login</span>;
    const { rerender, getByLabelText } = render(<SidePanel title={title()} titleKey="s1" onClose={() => {}}><input aria-label="name" /></SidePanel>);
    getByLabelText("name").focus();
    rerender(<SidePanel title={title()} titleKey="s1" onClose={() => {}}><input aria-label="name" /></SidePanel>);
    expect(document.activeElement).toBe(getByLabelText("name"));
  });
  it("another item moves focus to its title", () => {
    const { rerender, getByLabelText, getByRole } = render(<SidePanel title="One" onClose={() => {}}><input aria-label="name" /></SidePanel>);
    getByLabelText("name").focus();
    rerender(<SidePanel title="Two" onClose={() => {}}><input aria-label="name" /></SidePanel>);
    expect(document.activeElement).toBe(getByRole("heading", { name: "Two" }));
  });
});
