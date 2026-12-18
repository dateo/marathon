import { useEffect, useState } from "react";
import { LoaderCircle, Square } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ErrorLine } from "@/components/common";
import { api } from "@/lib/api";

// Stop: what Esc does in the terminal. Claude ends the current turn and waits
// for the next prompt; the conversation and the tmux session stay. The button
// says "Stopping…" at once and keeps saying it until the session reports that
// it no longer works (the button goes away then), at most STOP_WAIT_MS. It is
// danger-outline (dateo ConversationThread); in the composer it is an icon
// button in Send's place (icon). A failure stays in place until the next try:
// onError gets it where the caller has an error line, else it shows below.
export const STOP_WAIT_MS = 20000;

export function StopButton({ agent, session, size = "sm", icon = false, onError, className = "" }) {
  const [state, setState] = useState(""); // "" | "stopping" | "sent"
  const [error, setError] = useState("");
  useEffect(() => {
    if (state !== "sent") return undefined;
    const t = setTimeout(() => setState(""), STOP_WAIT_MS);
    return () => clearTimeout(t);
  }, [state]);
  const fail = (msg) => (onError ? onError(msg) : setError(msg));
  const stop = async () => {
    setState("stopping"); fail("");
    try { await api("/api/chat/interrupt", { agent, session }); setState("sent"); }
    catch (e) { setState(""); fail(`Could not stop the agent: ${String(e.message || "no answer").replace(/\.$/, "")}. Try again, or press Esc in its terminal.`); }
  };
  const busy = state !== "";
  const label = busy ? "Stopping…" : "Stop";
  const button = (
    <Button size={icon ? "icon" : size} variant="danger" disabled={busy} onClick={stop} className={className}
      aria-label={icon ? label : undefined} title={busy ? "The agent ends its current step" : "Stop what the agent is doing (Esc in the terminal)"}>
      {busy ? <LoaderCircle className="animate-spin" aria-hidden /> : <Square className="fill-current" aria-hidden />}{!icon && label}
    </Button>
  );
  if (onError || !error) return button;
  return <>{button}<ErrorLine>{error}</ErrorLine></>;
}
