import { api } from "@/lib/api";
import { waitEvent } from "@/lib/events";

// Operations the host worker runs (Containers and Sessions pages): queue one,
// then follow it until it has finished. Resolves with the finished job and its
// output; rejects with the broker's or the worker's explanation.
export async function runHostOp(body, { timeout = 120000 } = {}) {
  const queued = await api("/api/containers/action", body);
  const until = Date.now() + timeout;
  for (;;) {
    await waitEvent("host", 1500); // the broker says when the job moved on; else look again
    const d = await api(`/api/containers/job?id=${encodeURIComponent(queued.id)}`);
    if (d.job.state === "done") return { job: d.job, lines: d.lines };
    if (d.job.state === "failed") throw new Error(d.job.error || "The operation failed.");
    if (Date.now() > until) throw new Error(`“${d.job.title}” is still running; see Containers, Recent operations.`);
  }
}
