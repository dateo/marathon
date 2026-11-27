import { useState } from "react";
import { LoaderCircle, Square } from "lucide-react";
import { Button } from "@/components/ui/button";
import { toast } from "@/components/common";
import { api } from "@/lib/api";

// Stop: what Esc does in the terminal. Claude ends the current turn and waits
// for the next prompt; the conversation and the tmux session stay.
export function StopButton({ agent, session, size = "sm", className = "" }) {
  const [busy, setBusy] = useState(false);
  const stop = async () => {
    setBusy(true);
    try { await api("/api/chat/interrupt", { agent, session }); toast("Stopped. Claude waits for your next prompt."); }
    catch (e) { toast(e.message); }
    finally { setBusy(false); }
  };
  return (
    <Button size={size} variant="default" disabled={busy} onClick={stop} className={className}
      title="Stop what Claude is doing (Esc in the terminal)">
      {busy ? <LoaderCircle className="animate-spin" aria-hidden /> : <Square className="fill-current" aria-hidden />}Stop
    </Button>
  );
}
