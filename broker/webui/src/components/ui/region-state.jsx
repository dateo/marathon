import { useEffect, useState } from "react";
import { CircleX, LoaderCircle, RotateCcw, Unplug } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useConnected } from "@/lib/connection";
import { timeFmt } from "@/lib/format";
import { cn } from "@/lib/utils";

// dateo LoadingStates: nothing for the first 300ms, then a skeleton.
export const SKELETON_DELAY_MS = 300;
export function useDelayed(on, ms = SKELETON_DELAY_MS) {
  const [shown, setShown] = useState(false);
  useEffect(() => {
    if (!on) { setShown(false); return undefined; }
    const t = setTimeout(() => setShown(true), ms);
    return () => clearTimeout(t);
  }, [on, ms]);
  return on && shown;
}

// Skeleton: a block in the final shape, with the shimmer (index.css .skel; static under reduced motion).
export function Skeleton({ className }) {
  return <div aria-hidden className={cn("skel rounded-sm", className)} />;
}
function Lines() {
  return (
    <div className="flex flex-col gap-3 py-2">
      <Skeleton className="h-3 w-2/3" /><Skeleton className="h-3 w-1/2" /><Skeleton className="h-3 w-3/5" />
    </div>
  );
}

// regionStatus: the state of a region that loads data and retries on its own.
// Old data stays on a failed refresh (the page shows an inline line for that).
export const regionStatus = (data, error) => (data ? "ready" : error ? "error" : "loading");

// dateo RegionState: the one switch for a region that cannot show its content
// yet. status: "loading" | "error" | "none" | "ready". object names what the
// region holds in the plural ("sessions"): it makes the loading label and the
// error title. An error while the session broker is down is not this region's
// own: the outage banner says it, so the region only says when it loads.
// size: "region" (a dashed box in place of a whole card or page) or "inline".
export function RegionState({ status, object, error, updated, onRetry, skeleton, icon: Icon, title, text, action, size = "region", className, children }) {
  const connected = useConnected();
  const late = useDelayed(status === "loading");
  const [retrying, setRetrying] = useState(false);
  if (status === "ready") return children ?? null;
  if (status === "loading") {
    return (
      <div aria-busy="true" className={className}>
        <span className="sr-only">Loading {object}</span>
        {late && (skeleton || <Lines />)}
      </div>
    );
  }
  const box = size === "region"
    ? "flex flex-col items-start gap-1.5 rounded-md border border-dashed border-line p-4 text-table"
    : "flex flex-wrap items-baseline gap-x-1.5 gap-y-1 text-table";
  if (status === "error" && !connected) {
    return (
      <div className={cn(box, className)}>
        <Unplug className="size-5 text-muted" aria-hidden />
        <strong className="font-semibold">The {object} load when the session broker answers again.</strong>
        {updated && <span className="text-muted">Last updated {timeFmt.format(updated)}.</span>}
      </div>
    );
  }
  if (status === "error") {
    const retry = async () => {
      setRetrying(true);
      try { await onRetry(); } finally { setRetrying(false); }
    };
    return (
      <div role="alert" className={cn(box, className)}>
        <CircleX className={cn("text-danger", size === "region" ? "size-5" : "size-4 self-center")} aria-hidden />
        <strong className="font-semibold">The {object} could not be loaded.</strong>
        <span className="text-muted">
          {error ? `The broker answered: ${String(error).replace(/\.$/, "")}. ` : ""}
          {updated ? `Last updated ${timeFmt.format(updated)}. ` : ""}This page tries again by itself.
        </span>
        {onRetry && (
          <Button size="sm" onClick={retry} disabled={retrying} className="mt-1">
            {retrying ? <LoaderCircle className="animate-spin" aria-hidden /> : <RotateCcw aria-hidden />}{retrying ? "Retrying…" : "Retry"}
          </Button>
        )}
      </div>
    );
  }
  // none: the source holds nothing for this region.
  return (
    <div className={cn(box, className)}>
      {Icon && size === "region" && <Icon className="size-5 text-muted" aria-hidden />}
      <strong className="font-semibold">{title}</strong>
      {text && <span className="text-muted">{text}</span>}
      {action && <div className="mt-1 flex flex-wrap gap-2">{action}</div>}
    </div>
  );
}

// RefreshFailed: a refresh failed while the region still shows what it had
// (dateo RegionState: the old content stays, with an inline line above it).
// Nothing while the session broker is down: the outage banner says it.
export function RefreshFailed({ error }) {
  const connected = useConnected();
  if (!error || !connected) return null;
  return (
    <p role="alert" className="m-0 flex basis-full items-start gap-1.5 text-caption text-danger">
      <CircleX className="mt-px size-3.5 shrink-0" aria-hidden />
      The last refresh failed ({String(error).replace(/\.$/, "")}). What you see is from before; this page tries again by itself.
    </p>
  );
}
