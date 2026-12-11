import { describe, it, expect, afterEach } from "vitest";
import { render, screen, cleanup, within } from "@testing-library/react";
const { SessionPanel } = await import("@/pages/Sessions");

const id = "0b9c1f6e-1111-4222-8333-444455556666";
const panel = (s) => render(<SessionPanel s={{ agent: "claude-1", id, title: "Fix the login", lastActivity: 1, live: null, ...s }} busy="" op={() => {}} onDelete={() => {}} onClose={() => {}} />);

describe("Sessions detail", () => {
  afterEach(cleanup);

  it("lists the skills the session loaded, most used first", () => {
    panel({ skills: { "frontend-design:frontend-design": 1, "pstack:tdd": 3 } });
    const items = within(screen.getByRole("region", { name: "Skills" })).getAllByRole("listitem").map((li) => li.textContent);
    expect(items).toEqual(["pstack:tdd×3", "frontend-design:frontend-design"]);
  });

  it("says when no skill was used", () => {
    panel({});
    expect(screen.getByText("No skills used.")).toBeTruthy();
  });
});
