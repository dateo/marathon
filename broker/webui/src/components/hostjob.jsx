import { useCallback, useEffect, useState } from "react";
import { hideToast, showToast, useTick } from "@/components/common";
import { Banner } from "@/components/ui/banner";
import { Button } from "@/components/ui/button";
import { api } from "@/lib/api";
import { useEvent } from "@/lib/events";

// HostJobBar: an operation of the host worker (an update, a restart, a
// rebuild, saving .env) as a live toast on every page while it runs, and for
// a while after it ended, so you see it go on wherever you started it. A
// failed one is an error: a danger banner at the top of the page that stays
// until you dismiss it or start another operation. Not on the Containers
// page, which shows its operations itself.
export const DONE_SHOWN_MS = 15000;

export function elapsed(from, now) {
  const s = Math.max(0, Math.floor((now - Date.parse(from)) / 1000));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

export function HostJobBar({ page, className }) {
  const [job, setJob] = useState(null);
  const closed = "";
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
  const notice = hostJobNotice(job, page, closed, now);
  const text = notice?.text || "";
  const failure = notice?.tone === "danger";
  useEffect(() => {
    if (!notice || failure) { hideToast("hostjob"); return; }
    showToast("hostjob", notice);
  }, [text, notice?.tone, notice?.spin, notice?.action?.href]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => () => hideToast("hostjob"), []);
  // The failed job, kept until dismissed; another job replaces it.
  const [failed, setFailed] = useState(null);
  const [dismissed, setDismissed] = useState("");
  useEffect(() => {
    if (failure && job.id !== dismissed) setFailed(job);
    else if (job && failed && job.id !== failed.id) setFailed(null);
  }, [failure, job?.id]); // eslint-disable-line react-hooks/exhaustive-deps
  if (!failed || page === "containers") return null;
  return (
    <Banner tone="danger" className={className} title={`${failed.title} failed.`}
      text={failed.error ? `The host worker reported: ${String(failed.error).replace(/\.$/, "")}.` : undefined}
      actions={<Button asChild size="sm"><a href={`#/containers/job/${failed.id}`}>Details</a></Button>}
      onClose={() => { setDismissed(failed.id); setFailed(null); }} />
  );
}

// hostJobNotice: the toast for a job, or null when there is nothing to say.
export function hostJobNotice(job, page, closed, now) {
  if (!job || page === "containers" || closed === job.id) return null;
  const active = job.state === "queued" || job.state === "running";
  const ended = job.ended && !String(job.ended).startsWith("0001") ? Date.parse(job.ended) : 0;
  if (!active && (!ended || now - ended > DONE_SHOWN_MS)) return null;
  const failed = job.state === "failed";
  const label = job.labels?.[job.step];
  const word = job.state === "queued" ? "Waiting for the host worker"
    : active ? (label ? `${label}${job.labels.length > 1 ? ` (${job.step + 1} of ${job.labels.length})` : ""}` : "Running")
    : failed ? `Failed${job.error ? `: ${job.error}` : ""}` : "Done";
  const time = active && job.started && !String(job.started).startsWith("0001") ? ` · ${elapsed(job.started, now)}` : "";
  return {
    text: `${job.title} · ${word}${time}`, spin: active, tone: failed ? "danger" : active ? "info" : "success",
    action: { href: `#/containers/job/${job.id}`, label: "Details" },
  };
}
