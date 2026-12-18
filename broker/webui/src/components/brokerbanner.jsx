import { RotateCcw } from "lucide-react";
import { Banner } from "@/components/ui/banner";
import { Button } from "@/components/ui/button";
import { retryNow, useConnected } from "@/lib/connection";

// The session broker not answering: one danger banner at the top of the page
// for as long as it lasts (dateo Banner), instead of a toast and an error in
// every region. It goes in place when the broker answers again.
export function BrokerBanner({ className }) {
  const connected = useConnected();
  if (connected) return null;
  return (
    <Banner tone="danger" className={className} title="The session broker does not answer."
      text="Requests still appear in the agents' terminals. This page tries again every few seconds."
      actions={<Button size="sm" onClick={retryNow}><RotateCcw aria-hidden />Try now</Button>} />
  );
}
