import { describe, it, expect, afterEach } from "vitest";
import { render, screen, cleanup, act } from "@testing-library/react";
import { Toaster, toast } from "@/components/common";

afterEach(cleanup);

describe("toast", () => {
  it("can carry a link to act on it", () => {
    render(<Toaster />);
    act(() => toast("claude-2 waits for you: Allow Bash?", { href: "#/inbox/r/x1", label: "Open" }));
    expect(screen.getByText("claude-2 waits for you: Allow Bash?")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Open" }).getAttribute("href")).toBe("#/inbox/r/x1");
  });
});
