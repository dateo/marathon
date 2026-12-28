import { useEffect, useMemo, useRef, useState } from "react";
import { ArrowRight, Check, CornerDownRight, Crown, LoaderCircle, MessagesSquare, Pencil, Plus, Send, Trash2, X } from "lucide-react";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Tip } from "@/components/ui/tooltip";
import { Textarea } from "@/components/ui/input";
import { AgentChip, ErrorLine, toast, useTick } from "@/components/common";
import { KIND_LABEL, teamMatch } from "@/components/conversation";
import { api, SignedOut } from "@/lib/api";
import { absFmt, agentNumber, chatHash, rel } from "@/lib/format";
import { matches, shortId, talkPairs, teamRoster } from "@/lib/teamboard";
import { TaskItem } from "@/components/taskhandoff";
import { TeamScorecard } from "@/components/teamscore";
import { TeamRoles } from "@/components/teamroles";
import { TeamTuning } from "@/components/teamtuning";
import { LeadTaskForm, LeadTasks, leadTree } from "@/components/teamlead";

// The team board: one team at a glance. Left, its sessions as a tree (the
// leader, the sessions it spawned under it, the other members) with what each
// does now; right, who talks to whom and the team's conversation. A session
// or a pair filters the conversation; the composer writes to a session.

const KIND_TONE = { task: "info", result: "success", stop: "danger", question: "warning", prompt: "info" };
const STATE = {
  working: { dot: "bg-success", word: "working" },
  waiting: { dot: "bg-warning", word: "waits for you" },
  idle: { dot: "bg-line-strong", word: "idle" },
  ended: { dot: "border border-line-strong bg-transparent", word: "not running" },
};
const agentBar = (agent) => ({ borderLeftColor: agent ? `var(--chart-${agentNumber(agent)})` : "var(--border-strong)" });

// Party: a session in the conversation as its agent and a few words of its title.
function Party({ sid, agent, names }) {
  if (!sid) return <span className="font-medium text-fg">You</span>;
  const n = names.get(sid);
  return (
    <span className="inline-flex min-w-0 items-center gap-1.5">
      {agent ? <AgentChip agent={agent} /> : <span className="font-mono text-caption text-muted" translate="no">{shortId(sid)}</span>}
      {n?.role === "leader" && <Badge tone="success">leader</Badge>}
      {n?.title && <span className="min-w-0 truncate text-muted" title={n.title}>{n.title}</span>}
    </span>
  );
}

// onLead(sid), when given, offers to make a running member that neither
// leads nor was spawned for a task the team's leader.
function SessionRow({ r, selected, onSelect, onLead }) {
  const st = STATE[r.state] || STATE.ended;
  const canLead = onLead && r.role !== "leader" && !r.spawned && r.state !== "ended";
  return (
    <li className={r.depth ? "relative ml-5" : ""}>
      {r.depth > 0 && <CornerDownRight className="absolute -left-5 top-3 size-4 text-faint" aria-hidden />}
      <div className={`flex flex-col gap-1 rounded-md border-l-4 border-y border-r p-2.5 ${selected ? "border-y-brand border-r-brand bg-selected" : "border-y-line border-r-line bg-surface"}`}
        style={agentBar(r.agent)} data-session={r.sid}>
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <button type="button" onClick={onSelect} aria-pressed={selected}
            className="flex min-w-0 flex-1 items-center gap-2 rounded text-left"
            title={selected ? "Show the whole conversation" : "Show only this session's messages"}>
            <i className={`size-2.5 shrink-0 rounded-full ${st.dot}`} aria-hidden />
            <AgentChip agent={r.agent} />
            <Badge tone={r.role === "leader" ? "success" : "neutral"}>{r.spawned ? "spawned" : r.role}</Badge>
            <span className="text-caption text-muted">{st.word}</span>
          </button>
          {r.live && <Tip label="Open the chat"><Button asChild size="icon" variant="ghost" className="size-7"><a href={chatHash(r.agent, r.uuid)} aria-label={`Open the chat of ${r.agent}`}><MessagesSquare /></a></Button></Tip>}
          {canLead && <Button size="sm" variant="ghost" onClick={() => onLead(r.sid)}
            aria-label={`Make ${r.agent} ${r.title || shortId(r.sid)} the leader`} title="Make this session the team's leader (it stays leader)"><Crown />Make leader</Button>}
        </div>
        <p className="m-0 truncate text-table font-medium text-fg" title={r.title}>{r.title || <span className="font-mono text-caption text-muted">{shortId(r.sid)}</span>}</p>
        {r.task && <p className="m-0 truncate text-caption text-muted" title={r.task}>Task: {r.task}</p>}
        {r.step && <p className="m-0 truncate text-caption text-fg" title={r.step}>Now: {r.step}</p>}
        <p className="m-0 text-caption text-faint">
          {r.sent} sent · {r.received} received{r.last ? ` · last ${rel(r.last)} ago` : ""}
        </p>
      </div>
    </li>
  );
}

function Pair({ p, names, selected, onSelect }) {
  const kinds = Object.entries(p.kinds).map(([k, n]) => `${n} ${(KIND_LABEL[k] || k).toLowerCase()}${n === 1 ? "" : "s"}`).join(", ");
  return (
    <li>
      <button type="button" onClick={onSelect} aria-pressed={selected}
        className={`flex w-full min-w-0 flex-wrap items-center gap-1.5 rounded-md border px-2.5 py-1.5 text-left text-caption ${selected ? "border-brand bg-selected" : "border-line bg-surface hover:bg-subtle"}`}>
        <Party sid={p.from} agent={p.fromAgent} names={names} />
        <ArrowRight className="size-3.5 shrink-0 text-faint" aria-label="to" />
        <Party sid={p.to} agent={p.toAgent} names={names} />
        <span className="flex-1" />
        <span className="text-muted">{kinds}</span>
        <time className="text-faint" dateTime={p.last}>{rel(p.last)} ago</time>
      </button>
    </li>
  );
}

function Line({ m, names, focus }) {
  const you = !m.fromSession;
  const dim = focus && m.fromSession !== focus && m.toSession !== focus;
  return (
    <li className={`flex flex-col gap-1 rounded-md border-l-4 bg-surface px-3 py-2 ${you ? "bg-subtle" : ""} ${dim ? "opacity-50" : ""}`}
      style={agentBar(m.fromAgent)} data-message={m.id}>
      <div className="flex min-w-0 flex-wrap items-center gap-1.5 text-caption">
        <Party sid={m.fromSession} agent={m.fromAgent} names={names} />
        <ArrowRight className="size-3.5 shrink-0 text-faint" aria-label="to" />
        <Party sid={m.toSession} agent={m.toAgent} names={names} />
        <Badge tone={KIND_TONE[m.kind] || "neutral"}>{KIND_LABEL[m.kind] || m.kind}</Badge>
        <span className="flex-1" />
        {m.delivered
          ? <span className="inline-flex items-center gap-0.5 text-faint"><Check className="size-3.5" aria-hidden />received</span>
          : <span className="text-warning">waiting</span>}
        <time className="text-faint" dateTime={m.created} title={absFmt.format(new Date(m.created))}>{rel(m.created)} ago</time>
      </div>
      {m.text && <p className="m-0 whitespace-pre-wrap break-words text-table">{m.text}</p>}
    </li>
  );
}

// TeamFlow: how the team's sessions start (broker teamflow.go): in pstack's
// poteto-mode, and as a /goal that a check after each turn keeps going until
// the task's "Done when:" line (or a default) is met. Only an admin changes
// it: for everyone else the switches show the setting, disabled.
export function TeamFlow({ team, admin = false, onSignedOut }) {
  const [flow, setFlow] = useState(null);
  const [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    api("/api/teamflows").then((all) => { if (live) setFlow(all?.[team] || {}); })
      .catch((err) => { if (err instanceof SignedOut) onSignedOut?.(); else if (live) setError(err.message); });
    return () => { live = false; };
  }, [team]);
  const set = async (key, on) => {
    const next = { pstack: !!flow?.pstack, goal: !!flow?.goal, [key]: on };
    setFlow(next); setError("");
    try { await api(`/api/teamflows/${encodeURIComponent(team)}`, next, "PUT"); }
    catch (err) { if (err instanceof SignedOut) onSignedOut?.(); else { setError(err.message); setFlow(flow); } }
  };
  if (!flow) return error ? <ErrorLine>{error}</ErrorLine> : null;
  const box = (key, label, hint) => (
    <label className="flex items-center gap-2 text-caption text-muted pointer-coarse:min-h-target-touch" title={hint}>
      <input type="checkbox" checked={!!flow[key]} disabled={!admin} onChange={(e) => set(key, e.target.checked)} className="size-4" />
      {label}
    </label>
  );
  return (
    <div role="group" aria-label="How its sessions start" className="flex flex-wrap items-center gap-x-4 gap-y-1">
      {box("pstack", "pstack", "New sessions of the team start in /pstack:poteto-mode")}
      {box("goal", "Goal", "New sessions run as a /goal until the task's \"Done when:\" line, or a default check, is met")}
      {error && <ErrorLine>{error}</ErrorLine>}
    </div>
  );
}

// admin: only an admin edits, deletes, picks the leader and sets the flow.
export function TeamBoard({ view, activity, conversation, onReload, admin = false, onEdit, onDelete, onLead, onSignedOut }) {
  const t = view.team;
  const standing = (t.agents || []).length > 0;
  // A team its agents formed has no agents to start sessions on; once a
  // leader formed it, the human can give it agents (phei makes it standing).
  const led = !standing && (t.members || []).some((m) => m.role === "leader");
  const [filter, setFilter] = useState(null); // {session} or {pair}
  const [to, setTo] = useState("");
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const list = useRef(null);
  useTick(30000);

  const all = useMemo(() => (conversation?.messages || []).filter((m) => teamMatch(view, m)), [conversation, view]);
  const roster = useMemo(() => teamRoster(view, activity, all), [view, activity, all]);
  const names = useMemo(() => new Map(roster.map((r) => [r.sid, r])), [roster]);
  const pairs = useMemo(() => talkPairs(all), [all]);
  const shown = all.filter((m) => matches(m, filter));
  // Tasks for the leader carry what was handed out for them; the rest lists apart.
  const { leads, rest } = useMemo(() => leadTree(view.tasks), [view.tasks]);
  const open = rest.filter((k) => ["open", "assigned", "approval", "spawning"].includes(k.status));
  // The last finished tasks, newest first: their reports are the handoff the leader reads.
  const finished = rest.filter((k) => ["done", "failed", "cancelled"].includes(k.status))
    .sort((a, b) => String(b.updated || "").localeCompare(String(a.updated || ""))).slice(0, 8);
  const leaderRow = roster.find((r) => r.role === "leader");
  const last = shown.at(-1)?.id;
  useEffect(() => { const el = list.current; if (el) el.scrollTop = el.scrollHeight; }, [last]);
  useEffect(() => { if (filter?.session) setTo(filter.session); }, [filter]);
  // Only sessions phei can deliver to, and in this team.
  const targets = roster.filter((r) => (conversation?.sessions || []).some((s) => s.id === r.sid && !s.closed));

  const send = async (e) => {
    e.preventDefault();
    setBusy(true); setError("");
    try {
      await api("/api/phei/conversation", { session: to, text });
      setText("");
      toast("Sent. The agent gets it with its next step.");
      onReload?.();
    } catch (err) {
      if (err instanceof SignedOut) onSignedOut(); else setError(err.message);
    } finally { setBusy(false); }
  };

  return (
    <Card className="min-w-0" data-team={t.id}>
      <CardHeader className="flex flex-wrap items-center gap-2 border-b border-line">
        <CardTitle className="m-0">{t.name}</CardTitle>
        {standing ? <Badge tone="info">Standing</Badge> : <Badge tone="neutral">formed by its agents</Badge>}
        <span className="text-caption text-muted">
          Leader: {t.leaderAgent || leaderRow?.agent || "none chosen"}
          {leaderRow && t.leaderAgent && leaderRow.agent !== t.leaderAgent ? ` (acting: ${leaderRow.agent})` : ""}
          {standing && t.spawn ? ` · starts sessions ${t.spawn.mode === "free" ? "without asking" : "after you allow each"}, at most ${t.spawn.max}` : ""}
        </span>
        <span className="flex-1" />
        {standing && <>
          <Button asChild size="sm" variant="primary">
            <a href={`#/teams/new?agent=${encodeURIComponent(t.leaderAgent || t.agents[0])}&team=${encodeURIComponent(t.id)}`}><Plus />Start session</a>
          </Button>
          {admin && <Button size="sm" onClick={onEdit}><Pencil />Edit</Button>}
        </>}
        {admin && led && <Button size="sm" onClick={onEdit}><Pencil />Add agents</Button>}
        {/* Any team can go, also one its agents formed and left behind. */}
        {admin && <Button size="sm" variant="ghost" onClick={onDelete}><Trash2 />Delete</Button>}
      </CardHeader>
      <div className="border-b border-line p-4"><TeamScorecard team={t.id} onSignedOut={onSignedOut} /></div>
      {standing && <div className="border-b border-line p-4"><TeamTuning team={t.id} admin={admin} onSignedOut={onSignedOut} onChanged={onReload} /></div>}
      <div className="grid gap-4 p-4 lg:grid-cols-[minmax(280px,380px)_minmax(0,1fr)]">
        <section aria-label="Sessions" className="flex min-w-0 flex-col gap-3">
          <h3 className="m-0 text-label">Sessions</h3>
          {t.playbook ? <TeamRoles team={t} tasks={view.tasks} />
            : standing && <p className="m-0 flex flex-wrap items-center gap-2 text-caption text-muted">Agents: {t.agents.map((a) => <AgentChip key={a} agent={a} />)}</p>}
          {standing && <TeamFlow team={t.id} admin={admin} onSignedOut={onSignedOut} />}
          {roster.length === 0
            ? <p className="m-0 text-table text-muted">No session in the team. Start one with Start session.</p>
            : <ul className="m-0 flex list-none flex-col gap-2 p-0">
              {roster.map((r) => <SessionRow key={r.sid} r={r} selected={filter?.session === r.sid} onLead={admin ? onLead : undefined}
                onSelect={() => setFilter(filter?.session === r.sid ? null : { session: r.sid })} />)}
            </ul>}
          {standing && admin && <LeadTaskForm team={t.id} leaderAgent={t.leaderAgent || leaderRow?.agent || t.agents.find((a) => !a.startsWith("worker:"))}
            leaderRunning={!!leaderRow && leaderRow.state !== "ended"} onSent={onReload} onSignedOut={onSignedOut} />}
          <LeadTasks leads={leads} names={names} tasks={view.tasks} />
          {open.length > 0 && <>
            <h3 className="m-0 mt-1 text-label">Open tasks</h3>
            <ul className="m-0 flex list-none flex-col gap-1.5 p-0 text-table">
              {open.map((k) => <TaskItem key={k.id} k={k} names={names} tasks={view.tasks} />)}
            </ul>
          </>}
          {finished.length > 0 && <>
            <h3 className="m-0 mt-1 text-label">Finished tasks</h3>
            <ul className="m-0 flex list-none flex-col gap-1.5 p-0 text-table">
              {finished.map((k) => <TaskItem key={k.id} k={k} names={names} tasks={view.tasks} />)}
            </ul>
          </>}
        </section>
        <section aria-label="Conversation" className="flex min-w-0 flex-col gap-3">
          <h3 className="m-0 text-label">Who talks to whom</h3>
          {pairs.length === 0
            ? <p className="m-0 text-table text-muted">Nobody wrote yet. Agents write each other with phei's team tools (team_message, team_task).</p>
            : <ul aria-label="Who talks to whom" className="m-0 flex list-none flex-col gap-1.5 p-0">
              {pairs.map((p) => <Pair key={p.key} p={p} names={names} selected={filter?.pair === p.key}
                onSelect={() => setFilter(filter?.pair === p.key ? null : { pair: p.key })} />)}
            </ul>}
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="m-0 text-label">Conversation</h3>
            <span className="text-caption text-faint">{shown.length} of {all.length} messages, the last day</span>
            <span className="flex-1" />
            {filter && <Button size="sm" variant="ghost" onClick={() => setFilter(null)}><X />Show all</Button>}
          </div>
          {shown.length > 0 && (
            <ol ref={list} aria-label="Messages" className="m-0 flex max-h-[60vh] list-none flex-col gap-1.5 overflow-y-auto p-0">
              {shown.map((m) => <Line key={m.id} m={m} names={names} focus={filter?.session} />)}
            </ol>
          )}
          {error && <ErrorLine>{error}</ErrorLine>}
          <form aria-label="Write to a session" onSubmit={send} className="flex flex-col gap-2 border-t border-line pt-3">
            <label className="flex flex-wrap items-center gap-2 text-caption text-muted">To
              <select className="h-8 min-w-0 rounded-md border border-line-strong bg-surface px-2 text-table text-fg pointer-coarse:min-h-target-touch"
                value={targets.some((r) => r.sid === to) ? to : ""} onChange={(e) => setTo(e.target.value)} required>
                <option value="">Choose a session…</option>
                {targets.map((r) => <option key={r.sid} value={r.sid}>{r.agent}{r.role === "leader" ? " (leader)" : ""} · {r.title || shortId(r.sid)}</option>)}
              </select>
            </label>
            <Textarea aria-label="Message" rows={2} value={text} maxLength={8000} onChange={(e) => setText(e.target.value)}
              placeholder="An instruction, as if you typed it to the agent" />
            <div className="flex flex-wrap items-center gap-2">
              <Button type="submit" variant="primary" size="sm" disabled={busy || !targets.some((r) => r.sid === to) || !text.trim()}>
                {busy ? <LoaderCircle className="animate-spin" /> : <Send />}Send
              </Button>
              {targets.length === 0 && <span className="text-caption text-faint">No session of this team is connected to phei.</span>}
            </div>
          </form>
        </section>
      </div>
    </Card>
  );
}
