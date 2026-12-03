import { useCallback, useEffect, useState } from "react";
import { CircleCheck, CircleX, LoaderCircle, X } from "lucide-react";
import { useTick } from "@/components/common";
import { api } from "@/lib/api";
import { useEvent } from "@/lib/events";

// HostJobBar: an operation of the host worker (an update, a restart, a
// rebuild, saving .env) on every page while it runs, and for a while after
// it ended, so you see it go on wherever you started it. Not on the
// Containers page, which shows its operations itself.
export const DONE_SHOWN_MS = 15000;

export function elapsed(from, now) {
  const s = Math.max(0, Math.floor((now - Date.parse(from)) / 1000));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

export function HostJobBar({ page }) {
  const [job, setJob] = useState(null);
  const [closed, setClosed] = useState("");
  const [skew, setSkew] = useState(0); // this browser's clock minus the broker's
  const load = useCallback(async () => {
    try {
      const d = await api("/api/containers");
      setJob(d.jobs?.[0]?.job || null); // newest first
      if (d.now) setSkew(Date.now() - Date.parse(d.now));
    } catch { /* no host worker or signed out: nothing to show */ }
  }, []);
  useEffect(() => { load(); }, [load]);
  useEvent("host", load, 300);
  const active = job && (job.state === "queued" || job.state === "running");
  const now = useTick(active ? 1000 : 5000) - skew;
  useEffect(() => {
    const t = setInterval(load, active ? 10000 : 60000); // a fallback when live updates are off
    return () => clearInterval(t);
  }, [load, active]);
  if (!job || page === "containers" || closed === job.id) return null;
  const ended = job.ended && !String(job.ended).startsWith("0001") ? Date.parse(job.ended) : 0;
  if (!active && (!ended || now - ended > DONE_SHOWN_MS)) return null;
  const failed = job.state === "failed";
  const Icon = active ? LoaderCircle : failed ? CircleX : CircleCheck;
  const label = job.labels?.[job.step];
  const word = job.state === "queued" ? "Waiting for the host worker"
    : active ? (label ? `${label}${job.labels.length > 1 ? ` (${job.step + 1} of ${job.labels.length})` : ""}` : "Running")
    : failed ? "Failed" : "Done";
  return (
    <div role="status" className={`flex items-center gap-2 border-b px-3 py-1.5 text-caption sm:px-6 ${failed ? "border-danger-soft bg-danger-soft" : "border-line bg-brand-soft"}`}>
      <Icon className={`size-3.5 shrink-0 ${active ? "animate-spin text-brand" : failed ? "text-danger" : "text-success"}`} aria-hidden />
      <span className="min-w-0 flex-1 truncate">
        <b className="font-medium">{job.title}</b> · {word}{failed && job.error ? `: ${job.error}` : ""}
        {active && job.started && !String(job.started).startsWith("0001") && <span className="tabular-nums text-muted"> · {elapsed(job.started, now)}</span>}
      </span>
      <a href={`#/containers/job/${job.id}`} className="shrink-0 font-medium">Details</a>
      {!active && <button type="button" onClick={() => setClosed(job.id)} aria-label="Close" className="grid size-6 shrink-0 place-items-center rounded-sm text-muted hover:bg-hover"><X className="size-3.5" aria-hidden /></button>}
    </div>
  );
}
