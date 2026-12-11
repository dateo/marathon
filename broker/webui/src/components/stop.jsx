import { useEffect, useState } from "react";
import { LoaderCircle, Square } from "lucide-react";
import { Button } from "@/components/ui/button";
import { toast } from "@/components/common";
import { api } from "@/lib/api";

// Stop: what Esc does in the terminal. Claude ends the current turn and waits
// for the next prompt; the conversation and the tmux session stay. The button
// says "Stopping…" at once and keeps saying it until the session reports that
// it no longer works (the button goes away then), at most STOP_WAIT_MS.
export const STOP_WAIT_MS = 20000;

export function StopButton({ agent, session, size = "sm", className = "" }) {
  const [state, setState] = useState(""); // "" | "stopping" | "sent"
  useEffect(() => {
    if (state !== "sent") return undefined;
    const t = setTimeout(() => setState(""), STOP_WAIT_MS);
    return () => clearTimeout(t);
  }, [state]);
  const stop = async () => {
    setState("stopping");
    try { await api("/api/chat/interrupt", { agent, session }); setState("sent"); toast("Stopping. The agent ends its current step."); }
    catch (e) { setState(""); toast(e.message); }
  };
  const busy = state !== "";
  return (
    <Button size={size} variant="default" disabled={busy} onClick={stop} className={className} aria-live="polite"
      title="Stop what the agent is doing (Esc in the terminal)">
      {busy ? <LoaderCircle className="animate-spin" aria-hidden /> : <Square className="fill-current" aria-hidden />}{busy ? "Stopping…" : "Stop"}
    </Button>
  );
}
