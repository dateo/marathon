import { describe, it, expect, afterEach } from "vitest";
import { render, screen, cleanup } from "@testing-library/react";
import { AgentSwatch } from "@/components/ui/agent-swatch";
import { AgentChip } from "@/components/common";
import { Legend } from "@/components/charts";

// One swatch per agent (CR-marathon-24): claude-N in chart-N, the local-model
// agents after the five, named only where it stands alone.
afterEach(cleanup);

const colour = (el) => [...el.classList].find((c) => c.startsWith("bg-chart-"));

describe("AgentSwatch", () => {
  it("draws each agent in its chart colour", () => {
    const { container } = render(<>{["claude-1", "claude-2", "claude-5", "claude-local-1", "claude-local-3", "broker"].map((a) => <AgentSwatch key={a} agent={a} />)}</>);
    expect([...container.querySelectorAll("i")].map(colour)).toEqual(["bg-chart-1", "bg-chart-2", "bg-chart-5", "bg-chart-6", "bg-chart-8", "bg-chart-8"]);
  });

  it("is hidden from screen readers beside a name, and an image with its label alone", () => {
    const { container } = render(<><AgentSwatch agent="claude-2" /><AgentSwatch agent="claude-3" label="claude-3" /></>);
    expect(container.querySelector("i").getAttribute("aria-hidden")).toBe("true");
    expect(colour(screen.getByRole("img", { name: "claude-3" }))).toBe("bg-chart-3");
  });

  it("is the swatch of AgentChip and of the chart legend", () => {
    const { container } = render(<><AgentChip agent="claude-4" /><Legend agents={["claude-2"]} /></>);
    expect(screen.getByText("claude-4")).toBeTruthy();
    expect([...container.querySelectorAll("[data-agent-colour]")].map((e) => e.dataset.agentColour)).toEqual(["chart-4", "chart-2"]);
  });
});
