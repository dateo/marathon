import { useCallback, useEffect, useMemo, useState } from "react";
import { History, LoaderCircle, MessagesSquare, MoreHorizontal, Play, Plus, Search, Server, SquareTerminal, Trash2, Sparkles } from "lucide-react";
import { Card } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Table, TableHead, TableRow, TableCell } from "@/components/ui/table";
import { ConfirmDialog } from "@/components/ui/dialog";
import { AgentChip, StateBadge, EmptyState, ErrorLine, hideToast, showToast, toast, useTick } from "@/components/common";
import { currentStep, toolFor, toolWords } from "@/lib/sessions";
import { cacheShare } from "@/lib/cacheshare";
import { sessionState } from "@/lib/sessionstate";
import { RenameTitle } from "@/components/rename";
import { SidePanel, Facts } from "@/components/panel";
import { isLocalAgent } from "@/lib/agentlooks";
import { api, SignedOut } from "@/lib/api";
import { runHostOp } from "@/lib/hostops";
import { useEvent } from "@/lib/events";
import { agentNumber, chatHash, compact, rel, absFmt, plural, shortPath, termLink } from "@/lib/format";

// A session compacted this often keeps outgrowing its context: the page
// suggests splitting the work (#110).
export const COMPACT_SPLIT = 2;

// Sessions: the TUI's Sessions tab for the browser. Every agent's sessions,
// running and past, with their token use; resume, delete, start new ones. The
// list comes from the host worker (the TUI's own sessions.py), the live state
// (working, waiting for you) from the agents' relays.
// URL: #/sessions?q=&agent=&live=1&sort=usage, #/sessions/s/<agent>/<id>.

const labelOf = (s) => (s.pending ? "New session (no prompt yet)" : s.title || s.firstPrompt || "(no prompt)");
const inTokens = (u) => (u?.input || 0) + (u?.cacheWrite || 0);
// A session that has no transcript yet (a new one, or one waiting at a startup
// question) has no ID: its process stands in for it, in the URL too.
const sid = (s) => s.id || `pid${s.live?.pid || 0}`;
const keyOf = (s) => `${s.agent}/${sid(s)}`;

// stateOf: the session's state (lib/sessionstate.js); the host's report says
// whether it runs when the agent's activity has not seen it.
export function stateOf(s, act) {
  return sessionState(act ? { ...act, status: act.status || s.live?.status } : s.live ? { status: s.live.status } : null, { live: !!s.live, pending: !!s.pending });
}

function useSessions(onSignedOut) {
  const [data, setData] = useState(null);
  const [error, setError] = useState("");
  const load = useCallback(async () => {
    try { setData(await api("/api/sessions")); setError(""); } catch (e) {
      if (e instanceof SignedOut) onSignedOut(); else setError(e.message || "no answer");
    }
  }, [onSignedOut]);
  useEffect(() => { load(); const t = setInterval(load, 10000); return () => clearInterval(t); }, [load]);
  useEvent("sessions", load); // the host sent a new list
  return { data, error, reload: load };
}

// Typing updates the URL in place (no history entry per key) and re-routes.
function setSearch(hash) {
  history.replaceState(null, "", hash);
  window.dispatchEvent(new HashChangeEvent("hashchange"));
}

export function SessionsPage({ activity, query, open, onSignedOut }) {
  useTick(15000);
  const { data, error, reload } = useSessions(onSignedOut);
  const [ask, setAsk] = useState(null);
  const [busy, setBusy] = useState("");
  const [gone, setGone] = useState({}); // deleted sessions, hidden until the next list no longer has them
  const [failure, setFailure] = useState("");
  const q = query.get("q") || "", agent = query.get("agent") || "", liveOnly = query.get("live") === "1", byUsage = query.get("sort") === "usage", tokens = query.get("tokens") === "1";
  const href = (patch) => {
    const p = new URLSearchParams(query);
    for (const [k, v] of Object.entries(patch)) (v ? p.set(k, v) : p.delete(k));
    const s = p.toString();
    return `#/sessions${s ? `?${s}` : ""}`;
  };

  // Live state per session ID from the Agents page's activity reports.
  const acts = useMemo(() => {
    const m = new Map();
    for (const a of activity?.agents || []) for (const s of a.sessions || []) {
      if (s.sessionId) m.set(`${a.agent}/${s.sessionId}`, s);
      if (s.pid) m.set(`${a.agent}/pid${s.pid}`, s);
    }
    return m;
  }, [activity]);

  // A deleted session stays hidden until a list without it arrives (the host
  // lists every 30 s), at most 90 s (both times from this browser's clock).
  const listed = data?.report?.sessions;
  useEffect(() => {
    if (!listed) return;
    const keys = new Set(listed.map(keyOf));
    setGone((g) => {
      const keep = Object.entries(g).filter(([k, at]) => keys.has(k) && Date.now() - at < 90000);
      return keep.length === Object.keys(g).length ? g : Object.fromEntries(keep);
    });
  }, [listed]);
  const all = (listed || []).filter((s) => !gone[keyOf(s)]);
  const agents = [...new Set(all.map((s) => s.agent))].sort((a, b) => agentNumber(a) - agentNumber(b));
  const list = useMemo(() => {
    const needle = q.toLowerCase();
    const xs = all.filter((s) => (!agent || s.agent === agent) && (!liveOnly || s.live)
      && (!needle || [s.title, s.firstPrompt, s.cwd, s.id, s.gitBranch, s.agent].some((v) => (v || "").toLowerCase().includes(needle))));
    return byUsage ? [...xs].sort((a, b) => (b.usage?.output || 0) - (a.usage?.output || 0)) : xs;
  }, [all, agent, liveOnly, q, byUsage]);
  const tot = list.reduce((t, s) => ({ prompts: t.prompts + (s.prompts || 0), out: t.out + (s.usage?.output || 0), in: t.in + inTokens(s.usage), cr: t.cr + (s.usage?.cacheRead || 0) }), { prompts: 0, out: 0, in: 0, cr: 0 });
  const running = all.filter((s) => s.live).length;
  const worker = data?.worker;
  const reported = data?.report && !String(data.reportAt).startsWith("0001");
  const current = open && all.find((s) => s.agent === open.agent && sid(s) === open.id);

  const op = async (action, s) => {
    setBusy(`${action}:${keyOf(s)}`); setFailure("");
    showToast("session-op", { text: doingText({ action, s }), spin: true });
    try {
      const { lines } = await runHostOp({ action, service: s.agent, session: s.id });
      toast(lines[0] || "Done.");
      if (action === "session_delete") {
        setGone((g) => ({ ...g, [keyOf(s)]: Date.now() }));
        if (open) location.hash = href({});
      }
      await reload();
    } catch (e) {
      if (e instanceof SignedOut) { onSignedOut(); return; }
      setFailure(e.message);
    } finally { setBusy(""); hideToast("session-op"); }
  };
  const why = !worker?.connected ? "No host worker is connected" : undefined;

  return (
    <main id="main" className={`mx-auto flex w-full max-w-[1600px] flex-col gap-4 p-3 sm:p-6`}>
      <header className="flex flex-wrap items-end gap-x-6 gap-y-3">
        <div className="min-w-0 flex-1">
          <h1 className="m-0 text-page-title">Sessions</h1>
          <p className="m-0 text-table text-muted">
            {!data ? "Asking the host…" : !reported ? (worker?.connected ? "Waiting for the host worker's first list…" : "No host worker is connected.")
              : <>{plural(all.length, "session")} on {plural(agents.length, "agent")}, {running} running. <span title={absFmt.format(new Date(data.reportAt))}>Listed {rel(data.reportAt)} ago</span>, every 30&nbsp;s.</>}
          </p>
        </div>
        <Button asChild variant="primary"><a href={`#/sessions/new${agent ? `?agent=${encodeURIComponent(agent)}` : ""}`}><Plus />New session</a></Button>
      </header>

      {failure && <div className="flex"><ErrorLine>{failure}</ErrorLine></div>}
      {error && <ErrorLine>The broker did not answer ({error}). The page retries every few seconds.</ErrorLine>}
      {data && !worker?.connected && (
        <Card><EmptyState icon={Server} title={reported ? "The host worker is not connected" : "No host worker yet"}>
          The session list and Resume and Delete come from stackctl on the host. Keep stackctl open there, or run
          it as a service (<code className="text-data">make serve-install</code>). {reported && <>The list below is from {rel(data.reportAt)} ago.</>}
        </EmptyState></Card>
      )}

      {reported && (
        <>
          {/* One filter row above everything it scopes; all of it lives in the URL. */}
          <div className="flex flex-wrap items-center gap-2">
            <label className="relative min-w-[220px] flex-1 sm:max-w-sm">
              <span className="sr-only">Search sessions</span>
              <Search className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-faint" aria-hidden />
              <Input className="pl-8" type="search" placeholder="Title, prompt, folder, ID…" defaultValue={q}
                onChange={(e) => setSearch(href({ q: e.target.value }))} />
            </label>
            <nav aria-label="Agent" className="inline-flex flex-wrap rounded-md border border-line bg-surface p-0.5">
              {["", ...agents].map((a) => (
                <a key={a || "all"} href={href({ agent: a })} aria-current={a === agent ? "true" : undefined}
                  className={`flex items-center gap-1.5 rounded-[5px] px-3 py-1 text-label no-underline pointer-coarse:min-h-target-touch ${a === agent ? "bg-brand-soft text-brand" : "text-muted hover:bg-hover hover:text-fg"}`}>
                  {a ? <><i className="size-2 rounded-[2px]" style={{ background: `var(--chart-${agentNumber(a)})` }} aria-hidden />{a}</> : "All agents"}
                </a>
              ))}
            </nav>
            <a href={href({ live: liveOnly ? "" : "1" })} aria-pressed={liveOnly} role="button"
              className={`flex items-center rounded-md border px-3 py-1.5 text-label no-underline pointer-coarse:min-h-target-touch ${liveOnly ? "border-brand bg-brand-soft text-brand" : "border-line bg-surface text-muted hover:bg-hover"}`}>Running only</a>
            {/* Input, cache and context tokens: for a closer look; the side panel has them too. */}
            <a href={href({ tokens: tokens ? "" : "1" })} aria-pressed={tokens} role="button" title="Show input, cached and context tokens"
              className={`flex items-center rounded-md border px-3 py-1.5 text-label no-underline pointer-coarse:min-h-target-touch max-sm:hidden ${tokens ? "border-brand bg-brand-soft text-brand" : "border-line bg-surface text-muted hover:bg-hover"}`}>All tokens</a>
            <nav aria-label="Sort" className="inline-flex rounded-md border border-line bg-surface p-0.5">
              {[["", "Recent"], ["usage", "Most output"]].map(([k, v]) => (
                <a key={v} href={href({ sort: k })} aria-current={(k === "usage") === byUsage ? "true" : undefined}
                  className={`flex items-center rounded-[5px] px-3 py-1 text-label no-underline pointer-coarse:min-h-target-touch ${(k === "usage") === byUsage ? "bg-brand-soft text-brand" : "text-muted hover:bg-hover hover:text-fg"}`}>{v}</a>
              ))}
            </nav>
          </div>

          {Object.keys(data.report.errors || {}).length > 0 && (
            <ErrorLine>No list from {Object.entries(data.report.errors).map(([a, e]) => `${a} (${e.split("\n")[0]})`).join(", ")}. Its sessions are missing below.</ErrorLine>
          )}

          <Card className="min-w-0">
            {list.length === 0 ? (
              <EmptyState icon={History} title="No sessions match">Clear the search or the filters, or start a new session.</EmptyState>
            ) : (
              <>
                <ul className="m-0 flex list-none flex-col p-0 sm:hidden">
                  {list.map((s) => {
                    const st = stateOf(s, acts.get(`${s.agent}/${sid(s)}`));
                    return (
                      <li key={keyOf(s)} className="flex items-stretch border-b border-line">
                        <a href={s.id ? chatHash(s.agent, s.id) : `#/sessions/s/${s.agent}/${sid(s)}`} className="flex min-w-0 flex-1 flex-col gap-1 py-3 pl-4 pr-1 text-fg no-underline">
                          <span className="flex items-center justify-between gap-2"><AgentChip agent={s.agent} /><StateBadge st={st} /></span>
                          <span className="line-clamp-2 font-medium">{labelOf(s)}</span>
                          <span className="text-caption text-faint">{shortPath(s.cwd)} · {rel(new Date(s.lastActivity * 1000))} ago · {compact(s.usage?.output || 0)} out</span>
                        </a>
                        {/* Resume, Delete, tmux and the details: in the session's panel. */}
                        <a href={`#/sessions/s/${s.agent}/${sid(s)}`} aria-label={`Actions for ${labelOf(s)}`} title="Details and actions"
                          className="grid w-12 shrink-0 place-items-center text-muted no-underline hover:bg-hover"><MoreHorizontal className="size-5" aria-hidden /></a>
                      </li>
                    );
                  })}
                </ul>
                <div className="max-sm:hidden">
                  <Table>
                    <thead><tr>
                      <TableHead>Agent</TableHead><TableHead>State</TableHead><TableHead>Session</TableHead><TableHead>Project</TableHead>
                      <TableHead className="text-right">Prompts</TableHead><TableHead className="text-right">Output</TableHead>
                      {tokens && <><TableHead className="text-right">Input</TableHead><TableHead className="text-right">Cached</TableHead>
                      <TableHead className="text-right">Context</TableHead></>}<TableHead>Last active</TableHead><TableHead className="text-right">Operations</TableHead>
                    </tr></thead>
                    <tbody>
                      {list.map((s) => {
                        const act = acts.get(`${s.agent}/${sid(s)}`);
                        const st = stateOf(s, act);
                        const selected = open && s.agent === open.agent && sid(s) === open.id;
                        return (
                          <TableRow key={keyOf(s)} selected={selected} onClick={() => { location.hash = `#/sessions/s/${s.agent}/${sid(s)}`; }}>
                            <TableCell><AgentChip agent={s.agent} /></TableCell>
                            <TableCell>
                              <StateBadge st={st} />
                              {s.live?.tmux && <span className="block text-caption text-faint" translate="no">tmux {s.live.tmux}</span>}
                            </TableCell>
                            <TableCell className="max-w-[360px]">
                              <span className="block truncate font-medium" title={labelOf(s)}>{labelOf(s)}</span>
                              <span className="block truncate text-data text-faint" translate="no">{[s.id?.slice(0, 8), s.gitBranch].filter(Boolean).join(" · ")}</span>
                            </TableCell>
                            <TableCell className="max-w-[220px] truncate text-data text-muted" title={s.cwd} translate="no">{shortPath(s.cwd)}</TableCell>
                            <TableCell className="text-right tabular-nums">{s.prompts || 0}</TableCell>
                            <TableCell className="text-right tabular-nums" title={(s.usage?.output || 0).toLocaleString()}>{compact(s.usage?.output || 0)}</TableCell>
                            {tokens && <>
                              <TableCell className="text-right tabular-nums">{compact(inTokens(s.usage))}</TableCell>
                              <TableCell className="text-right tabular-nums">{compact(s.usage?.cacheRead || 0)}</TableCell>
                              <TableCell className="text-right tabular-nums">
                                {s.context ? compact(s.context) : "—"}
                                {s.compactions > 0 && <span className={`block text-caption ${s.compactions >= COMPACT_SPLIT ? "text-warning" : "text-faint"}`}
                                  title={`Claude Code compacted this session's context ${s.compactions === 1 ? "once" : `${s.compactions} times`}`}>compacted {s.compactions}×</span>}
                              </TableCell>
                            </>}
                            <TableCell className="whitespace-nowrap" title={absFmt.format(new Date(s.lastActivity * 1000))}>{rel(new Date(s.lastActivity * 1000))} ago</TableCell>
                            <TableCell onClick={(e) => e.stopPropagation()}>
                              <RowOps s={s} act={act} why={why} busy={busy} op={op} onDelete={() => setAsk(s)} />
                            </TableCell>
                          </TableRow>
                        );
                      })}
                    </tbody>
                    <tfoot>
                      <tr className="font-medium">
                        <td className="h-10 border-t border-line px-3" colSpan={4}>Total, {plural(list.length, "session")}</td>
                        <td className="h-10 border-t border-line px-3 text-right tabular-nums">{tot.prompts.toLocaleString()}</td>
                        <td className="h-10 border-t border-line px-3 text-right tabular-nums">{compact(tot.out)}</td>
                        {tokens && <>
                          <td className="h-10 border-t border-line px-3 text-right tabular-nums">{compact(tot.in)}</td>
                          <td className="h-10 border-t border-line px-3 text-right tabular-nums">{compact(tot.cr)}</td>
                        </>}
                        <td className="h-10 border-t border-line px-3" colSpan={tokens ? 3 : 2} />
                      </tr>
                    </tfoot>
                  </Table>
                </div>
              </>
            )}
          </Card>
          <p className="m-0 text-caption text-faint">
            Input counts fresh input and cache writes; cached is what the cache served. Cost per session is on the Usage page.
          </p>
        </>
      )}

      {open && (current
        ? <SessionPanel s={current} act={acts.get(`${current.agent}/${sid(current)}`)} why={why} busy={busy} op={op}
            onDelete={() => setAsk(current)} onClose={() => { location.hash = href({}); }} />
        : data && <SidePanel title="This session is not in the list" onClose={() => { location.hash = href({}); }}>
            <p className="m-0 text-table text-muted">It was deleted, or its agent did not answer the last listing.</p>
          </SidePanel>)}

      <ConfirmDialog open={!!ask} title={ask ? `Delete “${labelOf(ask).slice(0, 60)}”?` : ""} action="Delete session" tone="danger"
        onCancel={() => setAsk(null)} onConfirm={() => { const s = ask; setAsk(null); op("session_delete", s); }}>
        {ask && <>{ask.live && <>The session is still running: its agent process is ended and its tmux pane closed. </>}The transcript and file history of this session on {ask.agent} are removed for good; it can no longer be resumed.</>}
      </ConfirmDialog>
    </main>
  );
}

// What an operation is doing, said at once: the host worker takes a few
// seconds (ending a running session's Claude first).
function doingText({ action, s }) {
  const name = `“${labelOf(s).slice(0, 60)}” on ${s.agent}`;
  if (action === "session_delete") return s.live ? `Ending ${name}, then deleting it…` : `Deleting ${name}…`;
  if (action === "session_resume") return `Resuming ${name} in a new tmux window…`;
  return `Working on ${name}…`;
}

export function RowOps({ s, act, why, busy, op, onDelete, big }) {
  const size = big ? "default" : "sm";
  const running = (a) => busy === `${a}:${keyOf(s)}`;
  // A running session can be deleted once its turn has finished: the host worker ends it first.
  const working = s.live && (act?.status || s.live.status) === "busy";
  const reply = act?.waitingItem && (
    <Button asChild size={size} variant="primary"><a href={`#/inbox/r/${act.waitingItem}`}><MessagesSquare />{act.waiting === "interrupted" ? "Continue" : act.waiting === "idle" && !act.waitingOpen ? "Reply" : "Answer"}</a></Button>
  );
  const resume = !s.live && s.id && (
    <Button size={size} variant="default" disabled={!!why || !!busy} title={why || "Continue it in a new tmux window"} onClick={() => op("session_resume", s)}>
      {running("session_resume") ? <LoaderCircle className="animate-spin" /> : <Play />}Resume
    </Button>
  );
  const del = s.id && !working && (
    <Button size={size} variant={big ? "danger" : "ghost"} disabled={!!why || !!busy}
      title={why || (s.live ? "End the running session, then delete transcript and file history" : "Delete transcript and file history")} onClick={onDelete}
      aria-label={big ? undefined : `Delete ${labelOf(s)}`}>
      {running("session_delete") ? <LoaderCircle className="animate-spin" /> : <Trash2 />}{running("session_delete") ? (s.live ? "Ending…" : "Deleting…") : big ? "Delete" : ""}
    </Button>
  );
  if (!reply && !resume && !del) return <span className="block text-right text-caption text-faint">{s.live ? "Running" : ""}</span>;
  return <span className={`flex gap-1.5 ${big ? "" : "justify-end"}`}>{reply}{resume}{del}</span>;
}

export function SessionPanel({ s, act, why, busy, op, onDelete, onClose }) {
  const st = stateOf(s, act);
  const u = s.usage || {};
  const cached = cacheShare({ input: (u.input || 0) + (u.cacheWrite || 0) + (u.cacheRead || 0), cr: u.cacheRead || 0 });
  const models = Object.entries(s.models || {}).sort((a, b) => b[1] - a[1]);
  const skills = Object.entries(s.skills || {}).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
  return (
    <SidePanel title={s.id ? <RenameTitle agent={s.agent} session={s.id} title={labelOf(s)} /> : labelOf(s)} titleKey={`${s.agent}/${sid(s)}`} head={<><AgentChip agent={s.agent} /><StateBadge st={st} /></>} onClose={onClose}
      foot={<>
        {s.id && <Button asChild variant="primary"><a href={chatHash(s.agent, s.id)}><MessagesSquare />Open conversation</a></Button>}
        {s.live && act?.pane && !isLocalAgent(s.agent) && <Button asChild variant={s.id ? "default" : "primary"}><a href={termLink(s.agent, act.pane, `/#/sessions/s/${s.agent}/${sid(s)}`)}><SquareTerminal />Open tmux</a></Button>}
        <RowOps s={s} act={act} why={why} busy={busy} op={op} onDelete={onDelete} big />
        <Button asChild><a href={`#/sessions/new?agent=${encodeURIComponent(s.agent)}`}><Plus />New session on {s.agent}</a></Button>
      </>}>
      {currentStep(act) && <p className="m-0 text-table text-muted">Now: {currentStep(act)}</p>}
      {act?.tool && st.key === "working" && (
        <p className="m-0 rounded-md border border-line bg-subtle px-3 py-2 text-table">
          {toolWords(act.tool)}{toolFor(act.tool) ? <span className="text-muted"> · {toolFor(act.tool)}</span> : null}
        </p>
      )}
      <Facts rows={[
        ["Session ID", s.id, true],
        ["Folder", s.cwd, true],
        ["Branch", s.gitBranch, true],
        ["Running", s.live ? `pid ${s.live.pid}${s.live.tmux ? `, tmux ${s.live.tmux}` : ", outside tmux"}` : "No"],
        ["Model", s.model],
        ["Started", s.started ? absFmt.format(new Date(s.started * 1000)) : ""],
        ["Last active", `${rel(new Date(s.lastActivity * 1000))} ago (${absFmt.format(new Date(s.lastActivity * 1000))})`],
        ["Prompts", String(s.prompts || 0)],
        ["Transcript", s.size ? `${compact(s.size)}B` : ""],
      ]} />
      <section className="flex flex-col gap-2">
        <h3 className="m-0 text-label text-muted">Tokens</h3>
        <Facts rows={[
          ["Output", (u.output || 0).toLocaleString()],
          ["Input, fresh", (u.input || 0).toLocaleString()],
          ["Cache writes", (u.cacheWrite || 0).toLocaleString()],
          ["Cache reads", (u.cacheRead || 0).toLocaleString()],
          ["Input from the cache", cached == null ? "" : `${Math.round(100 * cached)} %`],
          ["API calls", (u.messages || 0).toLocaleString()],
          ["Context now", s.context ? s.context.toLocaleString() : ""],
          ["Compactions", s.compactions ? String(s.compactions) : ""],
        ]} />
        {s.compactions >= COMPACT_SPLIT && (
          <p className="m-0 text-caption text-warning">
            Its context was compacted {s.compactions} times: each time it loses detail and the next requests resend a summary.
            Hand the rest on as new tasks with a spec (team_task or team_spawn), or continue in a fresh session.
          </p>
        )}
        {models.length > 1 && <p className="m-0 text-caption text-faint">Output by model: {models.map(([m, n]) => `${m.replace(/^claude-/, "")} ${compact(n)}`).join(" · ")}</p>}
      </section>
      <section className="flex flex-col gap-2" aria-label="Skills">
        <h3 className="m-0 text-label text-muted">Skills</h3>
        {skills.length === 0 ? <p className="m-0 text-caption text-faint">No skills used.</p> : (
          <ul className="m-0 flex list-none flex-wrap gap-1.5 p-0">
            {skills.map(([name, n]) => (
              <li key={name} className="inline-flex items-center gap-1 rounded-sm border border-line bg-subtle px-2 py-0.5 text-table" translate="no">
                <Sparkles className="size-3.5 text-muted" aria-hidden />{name}{n > 1 && <span className="text-caption text-muted">×{n}</span>}
              </li>
            ))}
          </ul>
        )}
      </section>
      {s.pending && !act?.waitingItem && <p className="m-0 text-caption text-faint">This session has no prompt yet. If Claude Code shows a question at start (for example whether to trust the folder), it appears in the inbox; otherwise open its tmux to see the screen.</p>}
      {!s.live && <p className="m-0 text-caption text-faint">Resume continues this conversation with <code className="text-data">claude --resume</code> in a new window of {s.agent}'s tmux; it then appears on the Agents page and asks through the inbox.</p>}
    </SidePanel>
  );
}
