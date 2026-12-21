import { agentNumber } from "@/lib/format";
import { cn } from "@/lib/utils";

// The agent's colour: claude-N is chart-N everywhere (lib/format.js agentNumber).
// Whole class names, so Tailwind finds them.
const COLOUR = ["", "bg-chart-1", "bg-chart-2", "bg-chart-3", "bg-chart-4", "bg-chart-5", "bg-chart-6", "bg-chart-7", "bg-chart-8"];
const SIZE = { sm: "size-2", md: "size-2.5", lg: "size-4" };

// AgentSwatch: the one square in an agent's colour (dateo ObjectPill, CR-marathon-24).
// Beside the agent's name it is decoration; alone it needs a label, which
// screen readers read as an image ("claude-2").
export function AgentSwatch({ agent, label, size = "md", className }) {
  const n = agentNumber(agent);
  const named = label ? { role: "img", "aria-label": label } : { "aria-hidden": true };
  return <i data-agent-colour={`chart-${n}`} className={cn("inline-block shrink-0 rounded-xs", SIZE[size], COLOUR[n], className)} {...named} />;
}
