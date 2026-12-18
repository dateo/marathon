import { AgentCountCard } from "@/components/agentcount";
import { useCallback, useEffect, useRef, useState } from "react";
import { ArrowUpCircle, CircleCheck, CircleX, FileText, LoaderCircle, RotateCw, Search, Server, Settings2 } from "lucide-react";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Table, TableHead, TableRow, TableCell } from "@/components/ui/table";
import { ConfirmDialog } from "@/components/ui/dialog";
import { RegionState, RefreshFailed, regionStatus } from "@/components/ui/region-state";
import { AgentChip, EmptyState, ErrorLine, Why, useTick } from "@/components/common";
import { SidePanel, Facts } from "@/components/panel";
import { ModelsSection } from "@/components/models";
import { api, SignedOut } from "@/lib/api";
import { eventsLive, useEvent } from "@/lib/events";
import { rel, absFmt, plural } from "@/lib/format";

// Containers: the TUI's Containers tab for the browser. The broker cannot touch
// Docker; the host worker (stackctl on the host) reports the status and runs the
// operations, with the same code and the same status words as the TUI.

const TONE = { ok: "success", warn: "warning", err: "danger", dim: "neutral", info: "info" };
const StatusBadge = ({ b }) => (b && b.word && b.word !== "—" ? <Badge tone={TONE[b.tone] || "neutral"}>{b.word}</Badge> : <span className="text-faint">—</span>);

function useContainers(onSignedOut) {
  const [data, setData] = useState(null);
  const [error, setError] = useState("");
  const load = useCallback(async () => {
    try { setData(await api("/api/containers")); setError(""); } catch (e) {
      if (e instanceof SignedOut) onSignedOut(); else setError(e.message || "no answer");
    }
  }, [onSignedOut]);
  const busy = !!data?.jobs?.some((j) => ["queued", "running"].includes(j.job.state));
  useEffect(() => { load(); }, [load]);
  useEvent("host", load, 200);
  useEffect(() => {
    // Live updates say when the host reported or an operation moved on; polling stays as the fallback.
    const t = setInterval(() => { if (!eventsLive() || !busy) load(); }, busy ? 1500 : 5000);
    return () => clearInterval(t);
  }, [load, busy]);
  return { data, error, reload: load };
}

// What an operation ends, in plain words, from the Agents page's live sessions.
function sessionsOf(activity, agent) {
  return (activity?.agents || []).find((a) => a.agent === agent)?.sessions?.length || 0;
}

function confirmFor(op, svc, activity, services) {
  const all = (activity?.agents || []).reduce((n, a) => n + (a.sessions?.length || 0), 0);
  const ends = (n, agent) => (n
    ? <> {n === 1 ? "The" : "All"} <b className="text-fg">{plural(n, "running session")}</b> on {agent} and {n === 1 ? "its" : "their"} terminal windows close; the login stays.</>
    : <> No session runs on {agent} right now.</>);
  const names = (xs) => xs.map((x) => x.name).join(", ");
  switch (op) {
    case "update": {
      // Every container on the same image is recreated (as in the TUI).
      const group = services.filter((s) => s.image === svc.image && !s.orphan);
      const agents = group.filter((s) => s.agent);
      const n = agents.reduce((k, a) => k + sessionsOf(activity, a.name), 0);
      const what = <>The image is {svc.buildable ? "rebuilt" : "pulled"} and {group.length > 1 ? <>{group.length} containers that use it are recreated: <b className="text-fg">{names(group)}</b>.</> : "the container recreated."}</>;
      return agents.length
        ? { title: `Update ${svc.name}?`, action: group.length > 1 ? `Update ${group.length} containers` : `Update ${svc.name}`, tone: "danger",
            body: <>{what}{ends(n, names(agents))}</> }
        : { title: `Update ${svc.name}?`, action: `Update ${svc.name}`, tone: "primary",
            body: <>{what} Agents cannot use {group.length > 1 ? "them" : "it"} for the few seconds that takes.</> };
    }
    case "restart":
      return svc.agent
        ? { title: `Restart ${svc.name}?`, action: `Restart ${svc.name}`, tone: "danger", body: <>The container restarts.{ends(sessionsOf(activity, svc.name), svc.name)}</> }
        : { title: `Restart ${svc.name}?`, action: `Restart ${svc.name}`, tone: "primary", body: <>Agents cannot use it while it restarts.</> };
    case "update_all":
      return { title: "Update all images?", action: "Update all", tone: "danger",
        body: <>Pulls and rebuilds every image and recreates the containers that change. Agents that are recreated end their sessions; {all ? <b className="text-fg">{plural(all, "session")} run now</b> : "no session runs now"}.</> };
    case "apply":
      return { title: "Apply the configuration?", action: "Apply", tone: "danger",
        body: <>Runs scripts/up.sh: containers whose compose.yaml or .env settings changed are recreated, agents above the number are removed (their volumes stay). For an agent that ends its sessions; {all ? <b className="text-fg">{plural(all, "session")} run now</b> : "no session runs now"}.</> };
  }
  return null;
}

export function ContainersPage({ activity, admin, jobId, onSignedOut }) {
  useTick(10000);
  const { data, error, reload } = useContainers(onSignedOut);
  const [ask, setAsk] = useState(null); // { op, svc }
  const [busy, setBusy] = useState("");
  const [failure, setFailure] = useState("");

  const run = async (op, svc) => {
    setBusy(`${op}:${svc?.name || ""}`);
    setFailure("");
    try {
      const j = await api("/api/containers/action", { action: op, service: svc?.name || "" });
      await reload();
      location.hash = `#/containers/job/${j.id}`;
    } catch (e) {
      if (e instanceof SignedOut) { onSignedOut(); return; }
      setFailure(e.message);
    } finally { setBusy(""); }
  };
  const request = (op, svc) => (confirmFor(op, svc, activity, services) ? setAsk({ op, svc }) : run(op, svc));

  const report = data?.report;
  const reported = report && data.reportAt && !data.reportAt.startsWith("0001");
  const worker = data?.worker;
  const services = report?.services || [];
  const active = data?.jobs?.find((j) => ["queued", "running"].includes(j.job.state))?.job;
  const updates = services.filter((s) => s.imageState?.word === "Update available" || s.imageState?.word === "Old image: recreate").length;
  const drift = services.filter((s) => s.config?.tone === "warn").length;
  const claude = report?.claude || {};
  const dialog = ask && confirmFor(ask.op, ask.svc, activity, services);
  const disabled = !worker?.connected || !!active;
  const why = !worker?.connected ? "No host worker is connected" : active ? `“${active.title}” is running` : undefined;

  return (
    <main id="main" className={`mx-auto flex w-full max-w-[1600px] flex-col gap-4 p-3 sm:p-6`}>
      <header className="flex flex-wrap items-end gap-x-6 gap-y-3">
        <div className="min-w-0 flex-1">
          <h1 className="m-0 text-page-title">Containers</h1>
          <p className="m-0 text-table text-muted">
            {!data ? ""
              : worker?.connected && !reported ? "The host worker is connected; waiting for its first report…"
              : worker?.connected ? <>Reported by stackctl {worker.mode === "serve" ? "(service)" : "(terminal UI)"} on {report.host || "the host"}, <span title={absFmt.format(new Date(data.reportAt))}>{rel(data.reportAt)} ago</span>.</>
              : "No host worker is connected."}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button onClick={() => run("check")} disabled={disabled || report?.checking} aria-describedby={why ? "ops-why" : undefined}>
            {report?.checking ? <LoaderCircle className="animate-spin" /> : <Search />}{report?.checking ? "Checking…" : "Check for updates"}
          </Button>
          <Button onClick={() => request("apply")} disabled={disabled} aria-describedby={why ? "ops-why" : undefined}><Settings2 />Apply configuration</Button>
          <Button variant={updates ? "primary" : "default"} onClick={() => request("update_all")} disabled={disabled} aria-describedby={why ? "ops-why" : undefined}><ArrowUpCircle />Update all</Button>
          {why && <Why id="ops-why" className="basis-full text-right">Operations are off. {why}.</Why>}
        </div>
      </header>

      {failure && <div className="flex"><ErrorLine>{failure}</ErrorLine></div>}
      {data ? <RefreshFailed error={error} /> : <RegionState status={regionStatus(data, error)} object="containers" error={error} onRetry={reload} />}

      {data && !worker?.connected && (
        <Card><EmptyState icon={Server} title={report ? "The host worker is not connected" : "No host worker yet"}>
          The broker has no access to Docker; stackctl on the host runs the operations. Keep stackctl open on the host,
          or run it as a service: <code className="text-data">make serve-install</code> (docs: “How do I run the host worker?”).
          {report && <> The table shows the last report, from {rel(data.reportAt)} ago.</>}
        </EmptyState></Card>
      )}

      {admin && <AgentCountCard disabled={disabled} why={why} sessionsOf={(a) => sessionsOf(activity, a)} onSignedOut={onSignedOut} />}

      <ModelsSection admin={admin} onSignedOut={onSignedOut} />

      {report && (
        <Card className="min-w-0">
          <CardHeader>
            <CardTitle>{plural(services.length, "service")}</CardTitle>
            <span className="flex flex-wrap items-center gap-x-3 gap-y-1 text-caption text-faint">
              {claude.installed && (claude.latest && claude.latest !== claude.installed
                ? <Badge tone="warning">Claude Code {claude.installed} › {claude.latest}</Badge>
                : <span>Claude Code {claude.installed}{claude.latest ? " (latest)" : ""}</span>)}
              {report.checkedAt
                ? <span title={absFmt.format(new Date(report.checkedAt))}>{updates ? `${plural(updates, "image")} can be updated` : "All images current"} · checked {rel(report.checkedAt)} ago</span>
                : <span>Not checked for updates yet</span>}
              {drift > 0 && <Badge tone="warning">{plural(drift, "container")} {drift === 1 ? "needs" : "need"} Apply configuration</Badge>}
            </span>
          </CardHeader>
          {report.error && <p className="m-0 px-4 pb-3 text-table text-danger">Docker Compose answered: {report.error}</p>}
          {/* Phones: one card per service, the operations always in view. */}
          <ul className="m-0 flex list-none flex-col p-0 sm:hidden">
            {services.map((s) => (
              <li key={s.name} className="flex flex-col gap-2 border-t border-line px-4 py-3">
                <div className="flex items-center justify-between gap-2">
                  {s.agent ? <AgentChip agent={s.name} /> : <span className="font-medium" translate="no">{s.name}</span>}
                  <StatusBadge b={s.state} />
                </div>
                <div className="flex flex-wrap gap-1.5"><StatusBadge b={s.imageState} /><StatusBadge b={s.config} /></div>
                {s.notes?.length > 0 && <span className="text-caption text-faint">{s.notes.join(" · ")}</span>}
                <Ops s={s} needs={needsUpdate(s)} disabled={disabled} why={why} request={request} run={run} />
              </li>
            ))}
          </ul>
          <div className="max-sm:hidden"><Table>
            <thead><tr>
              <TableHead>Service</TableHead><TableHead>State</TableHead><TableHead>Image</TableHead>
              <TableHead>Configuration</TableHead><TableHead>Docker status</TableHead><TableHead className="text-right">Operations</TableHead>
            </tr></thead>
            <tbody>
              {services.map((s) => {
                const needs = needsUpdate(s);
                return (
                  <TableRow key={s.name} className="cursor-default">
                    <TableCell>
                      {s.agent ? <AgentChip agent={s.name} /> : <span translate="no">{s.name}</span>}
                      <span className="block max-w-[260px] truncate text-data text-faint" title={s.image} translate="no">{s.image}</span>
                    </TableCell>
                    <TableCell><StatusBadge b={s.state} /></TableCell>
                    <TableCell>
                      <StatusBadge b={s.imageState} />
                      {s.notes?.length > 0 && <span className="mt-0.5 block max-w-[320px] text-caption text-faint">{s.notes.join(" · ")}</span>}
                    </TableCell>
                    <TableCell><StatusBadge b={s.config} /></TableCell>
                    <TableCell className="whitespace-nowrap text-muted">{s.status || "—"}</TableCell>
                    <TableCell><Ops s={s} needs={needs} disabled={disabled} why={why} request={request} run={run} className="justify-end" /></TableCell>
                  </TableRow>
                );
              })}
            </tbody>
          </Table></div>
        </Card>
      )}

      {data?.jobs?.length > 0 && (
        <Card className="min-w-0">
          <CardHeader><CardTitle>Recent operations</CardTitle><span className="text-caption text-faint">The broker keeps the last 20, until it restarts.</span></CardHeader>
          <Table>
            <thead><tr><TableHead>Operation</TableHead><TableHead>Result</TableHead><TableHead>Started</TableHead><TableHead className="text-right">Output</TableHead></tr></thead>
            <tbody>
              {data.jobs.map(({ job: j, lines }) => (
                <TableRow key={j.id} selected={j.id === jobId} onClick={() => { location.hash = `#/containers/job/${j.id}`; }}>
                  <TableCell><a href={`#/containers/job/${j.id}`} className="text-fg no-underline hover:underline">{j.title}</a></TableCell>
                  <TableCell><JobBadge state={j.state} /></TableCell>
                  <TableCell title={absFmt.format(new Date(j.created))}>{rel(j.created)} ago</TableCell>
                  <TableCell className="text-right tabular-nums text-muted">{plural(lines, "line")}</TableCell>
                </TableRow>
              ))}
            </tbody>
          </Table>
        </Card>
      )}

      {jobId && <JobPanel id={jobId} onClose={() => { location.hash = "#/containers"; }} onSignedOut={onSignedOut} onDone={reload} />}

      <ConfirmDialog open={!!dialog} title={dialog?.title} action={dialog?.action} tone={dialog?.tone}
        onCancel={() => setAsk(null)} onConfirm={() => { const a = ask; setAsk(null); run(a.op, a.svc); }}>
        {dialog?.body}
      </ConfirmDialog>
      {busy && <span className="sr-only" role="status">Sending…</span>}
    </main>
  );
}

const needsUpdate = (s) => ["Update available", "Old image: recreate", "Not built", "Not pulled"].includes(s.imageState?.word);

function Ops({ s, needs, disabled, why, request, run, className = "" }) {
  return (
    <span className={`flex flex-wrap gap-1.5 ${className}`}>
      <Button size="sm" variant={needs ? "primary" : "default"} disabled={disabled || s.orphan} aria-describedby={why ? "ops-why" : s.orphan ? `why-${s.name}` : undefined}
        onClick={() => request("update", s)}><ArrowUpCircle />Update</Button>
      <Button size="sm" disabled={disabled || !s.running} aria-describedby={why ? "ops-why" : !s.running ? `why-${s.name}` : undefined} onClick={() => request("restart", s)}><RotateCw />Restart</Button>
      <Button size="sm" variant="ghost" disabled={disabled} aria-describedby={why ? "ops-why" : undefined} onClick={() => run("logs", s)}><FileText />Logs</Button>
      {!why && (s.orphan || !s.running) && (
        <Why id={`why-${s.name}`} className="basis-full">
          {[s.orphan && "Not in the selected profile: apply the configuration to update it.", !s.running && "Restart: it is not running."].filter(Boolean).join(" ")}
        </Why>
      )}
    </span>
  );
}

function JobBadge({ state }) {
  switch (state) {
    case "queued": return <Badge tone="neutral"><LoaderCircle className="animate-spin" />Waiting for the host</Badge>;
    case "running": return <Badge tone="info"><LoaderCircle className="animate-spin" />Running</Badge>;
    case "done": return <Badge tone="success"><CircleCheck />Done</Badge>;
    default: return <Badge tone="danger"><CircleX />Failed</Badge>;
  }
}

// The operation's progress and output, read incrementally while it runs.
function JobPanel({ id, onClose, onSignedOut, onDone }) {
  const [job, setJob] = useState(null);
  const [lines, setLines] = useState([]);
  const [missing, setMissing] = useState("");
  const total = useRef(0);
  const pre = useRef(null);
  const stick = useRef(true);

  useEffect(() => {
    let stop = false, timer;
    total.current = 0;
    setLines([]); setJob(null); setMissing("");
    const load = async () => {
      try {
        const d = await api(`/api/containers/job?id=${encodeURIComponent(id)}&from=${total.current}`);
        if (stop) return;
        total.current = d.total;
        if (d.lines.length) setLines((xs) => [...xs, ...d.lines].slice(-5000));
        setJob(d.job);
        if (["queued", "running"].includes(d.job.state)) timer = setTimeout(load, 1000);
        else onDone();
      } catch (e) {
        if (e instanceof SignedOut) { onSignedOut(); return; }
        if (!stop) setMissing(e.message);
      }
    };
    load();
    return () => { stop = true; clearTimeout(timer); };
  }, [id, onSignedOut, onDone]);

  useEffect(() => { if (stick.current && pre.current) pre.current.scrollTop = pre.current.scrollHeight; }, [lines]);

  if (missing) {
    return <SidePanel title="This operation is not available" onClose={onClose}><p className="m-0 text-table text-muted">{missing}</p></SidePanel>;
  }
  return (
    <SidePanel title={job?.title || "Loading…"} head={job && <JobBadge state={job.state} />} onClose={onClose}
      foot={<Button onClick={onClose}>Close</Button>}>
      {job && (
        <>
          <Facts rows={[
            ["Started", job.started && !job.started.startsWith("0001") ? absFmt.format(new Date(job.started)) : "Not yet"],
            ["Finished", job.ended && !job.ended.startsWith("0001") ? absFmt.format(new Date(job.ended)) : ""],
          ]} />
          {job.labels?.length > 1 && (
            <ol className="m-0 flex list-none flex-col gap-1 p-0 text-table">
              {job.labels.map((l, i) => {
                const done = job.state === "done" || i < job.step;
                const now = job.state === "running" && i === job.step;
                return (
                  <li key={l} className={`flex items-center gap-2 ${done || now ? "text-fg" : "text-faint"}`}>
                    {done ? <CircleCheck className="size-4 text-success" aria-hidden /> : now ? <LoaderCircle className="size-4 animate-spin text-brand" aria-hidden /> : <span className="size-4 rounded-full border border-line" aria-hidden />}
                    {l}
                  </li>
                );
              })}
            </ol>
          )}
          {job.state === "failed" && <ErrorLine>{job.error || "The operation failed."} The output below shows where.</ErrorLine>}
          {job.state === "done" && <p className="m-0 flex items-center gap-1.5 text-table text-success"><CircleCheck className="size-4" aria-hidden />Finished. The table shows the new state.</p>}
          <pre ref={pre} onScroll={(e) => { const el = e.currentTarget; stick.current = el.scrollTop + el.clientHeight >= el.scrollHeight - 24; }}
            className="m-0 max-h-[55vh] min-h-40 flex-1 overflow-auto rounded-md border border-line bg-sunken p-3 text-data whitespace-pre-wrap break-words" translate="no" aria-label="Output">
            {lines.length ? lines.join("\n") : job.state === "queued" ? "Waiting for the host worker to pick this up…" : "No output yet."}
          </pre>
        </>
      )}
    </SidePanel>
  );
}
