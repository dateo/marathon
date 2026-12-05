import { useState } from "react";
import { ThinkingOrb } from "thinking-orbs";
import { Hand, LoaderCircle, LogIn, Pencil, Plus, PlugZap, Bot, SquareTerminal, RotateCcw, X } from "lucide-react";
import { Card, CardHeader, CardContent } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { AgentChip, EmptyState, toast, useTick } from "@/components/common";
import { StopButton } from "@/components/stop";
import { AgentLookDialog } from "@/components/agentlook";
import { AgentFace } from "@/components/agentface";
import { agentNumber, chatHash, compact, rel, shortPath, absFmt, plural, termLink } from "@/lib/format";
import { api } from "@/lib/api";
import { currentStep, toolFor, toolWords } from "@/lib/sessions";

// The title page: every agent as a room, every running Claude session as a bot
// at its desk. Their faces show the work (thinking, waiting on shells, wary when
// a question waits, asleep when idle long), and the bubble says it in plain words.

function chartColor(agent) {
  return getComputedStyle(document.documentElement).getPropertyValue(`--chart-${agentNumber(agent)}`).trim() || undefined;
}

const SLEEP_AFTER = 10 * 60; // seconds idle before a bot dozes off

// mood: the inbox's open requests first, then a question or dialog on the
// session's screen (Claude Code's "waiting"), before any background shells.
export function mood(s) {
  if (s.waiting === "permission" || s.waiting === "question" || s.waiting === "ask" || s.waiting === "interrupted" || s.waiting === "dialog" || (s.waiting === "idle" && s.waitingOpen > 0)) return "waiting";
  if (s.status === "waiting") return "waiting";
  if (s.status === "busy") return "working";
  if (s.shells > 0) return "background";
  if (s.new) return "new";
  return Date.now() / 1000 - s.since > SLEEP_AFTER ? "sleeping" : "idle";
}

function Bubble({ s, m }) {
  const tool = s.tool && [toolWords(s.tool), toolFor(s.tool)].filter(Boolean).join(" · ");
  let line, sub;
  switch (m) {
    case "waiting":
      line = !s.waiting || (s.waiting === "idle" && !(s.waitingOpen > 0)) ? "Waits for you in the terminal"
        : s.waiting === "idle" ? `Finished, ${s.waitingOpen === 1 ? "1 open point" : `${s.waitingOpen} open points`} for you`
        : s.waiting === "interrupted" ? "Interrupted: a background command was stopped"
        : s.waiting === "dialog" ? "Asks before it starts"
        : s.waiting === "question" || s.waiting === "ask" ? "Has a question for you" : "Waits for your decision";
      sub = s.waiting === "interrupted" ? "The session restarted mid-task and does not continue by itself."
        : line === "Waits for you in the terminal" ? s.waitingFor : tool;
      break;
    case "working":
      line = tool || "Thinking";
      break;
    case "background":
      line = `Waiting for ${s.shells === 1 ? "a background shell" : `${s.shells} background shells`}`;
      sub = "Continues by itself when they finish.";
      break;
    case "new":
      line = "New session, no prompt yet";
      break;
    default:
      line = s.waiting === "idle"
        ? (s.waitingOpen > 0 ? `Finished, ${s.waitingOpen === 1 ? "1 open point" : `${s.waitingOpen} open points`} for you` : "Finished, waiting for your next prompt")
        : `Idle for ${rel(new Date(s.since * 1000))}`;
      sub = s.text;
  }
  return (
    <div className="relative min-w-0 flex-1 rounded-md border border-line bg-subtle px-3 py-2">
      <span aria-hidden className="absolute -left-[7px] top-4 size-3 rotate-45 border-b border-l border-line bg-subtle" />
      <p className="m-0 flex items-center gap-2 text-table font-medium text-fg">
        {m === "working" && !tool && <ThinkingOrb state="working" size={20} />}
        <span className="min-w-0 truncate" title={line}>{line}</span>
      </p>
      {sub && <p className="m-0 mt-0.5 line-clamp-2 text-caption text-muted">{sub}</p>}
    </div>
  );
}

function Desk({ agent, s, color, canStop }) {
  const m = mood(s);
  const face = m === "waiting" && s.waiting === "interrupted" ? "interrupted"
    : m === "idle" && s.waiting === "idle" ? "finished" : m;
  return (
    <article className="flex flex-col gap-3 rounded-md border border-line bg-surface p-3 pt-5">
      <div className="flex items-start gap-3">
        <div className="relative shrink-0">
          <AgentFace mood={face} color={color} />
          {m === "waiting" && (
            <span className="absolute -right-1 -top-1 grid size-6 animate-bounce place-items-center rounded-full bg-warning text-surface shadow-sm" aria-hidden>
              <Hand className="size-3.5" />
            </span>
          )}
        </div>
        <Bubble s={s} m={m} />
      </div>
      <div className="flex min-w-0 flex-col gap-0.5">
        <h4 className="m-0 truncate text-table font-semibold" title={s.title || s.prompt}>
          {s.sessionId
            ? <a href={chatHash(agent, s.sessionId)} className="text-fg no-underline hover:underline pointer-coarse:inline-block pointer-coarse:py-2.5">{s.title || s.prompt || "Untitled session"}</a>
            : s.title || s.prompt || "Untitled session"}
        </h4>
        {currentStep(s) && <p className="m-0 truncate text-caption text-muted" title={currentStep(s)}>{currentStep(s)}</p>}
        <p className="m-0 truncate text-data text-faint" translate="no" title={s.cwd}>{shortPath(s.cwd)}</p>
        <p className="m-0 text-caption text-faint" title={absFmt.format(new Date(s.since * 1000))}>
          {[s.window && `tmux ${s.window}`, s.context ? `context ${compact(s.context)}` : null, s.model && s.model.replace(/^claude-/, "")]
            .filter(Boolean).join(" · ")}
        </p>
      </div>
      <div className="flex flex-wrap gap-2">
        {m === "waiting" || s.waiting === "idle" ? (
          <Button asChild variant={m === "waiting" ? "primary" : "default"} size="sm">
            <a href={`#/inbox/r/${s.waitingItem}`}>{s.waiting === "interrupted" ? "Continue" : m === "waiting" ? "Answer" : "Reply"}</a>
          </Button>
        ) : null}
        {canStop && m === "working" && s.sessionId && s.pane && <StopButton agent={agent} session={s.sessionId} />}
        {s.sessionId && <Button asChild size="sm" variant="ghost"><a href={chatHash(agent, s.sessionId)}>Open conversation</a></Button>}
      </div>
    </article>
  );
}

// Work an agent reported through the stack MCP server (notify_start/progress/end).
const RUN_END = {
  success: { tone: "success", word: "Done" }, failure: { tone: "danger", word: "Failed" },
  cancelled: { tone: "neutral", word: "Cancelled" }, abandoned: { tone: "warning", word: "Abandoned" },
};
function Runs({ runs }) {
  if (!runs?.length) return null;
  return (
    <ul className="m-0 mb-3 flex list-none flex-col gap-2 p-0" aria-label="Reported work">
      {runs.slice(0, 5).map((r) => {
        const end = RUN_END[r.status];
        return (
          <li key={r.id} className="flex flex-col gap-1 rounded-md border border-line bg-subtle px-3 py-2">
            <div className="flex items-center gap-2">
              {end ? <Badge tone={end.tone}>{end.word}</Badge> : <Badge tone="info"><LoaderCircle className="animate-spin" aria-hidden />Working</Badge>}
              <span className="min-w-0 flex-1 truncate text-table font-medium" title={r.title}>{r.title}</span>
              <span className="shrink-0 text-caption text-faint" title={absFmt.format(new Date(r.updated))}>
                {r.step && !end ? `${r.step} · ` : ""}{rel(new Date(r.updated))} ago
              </span>
            </div>
            {!end && (
              <span className="flex h-1.5 overflow-hidden rounded-full bg-surface" role="progressbar" aria-label={r.title}
                aria-valuemin={0} aria-valuemax={100} aria-valuenow={r.percent ? Math.round(r.percent) : undefined}>
                <span className={`h-full rounded-full bg-brand ${r.percent ? "" : "w-1/3 animate-pulse"}`} style={r.percent ? { width: `${r.percent}%` } : undefined} />
              </span>
            )}
            {r.message && <p className="m-0 line-clamp-2 text-caption text-muted">{r.message}</p>}
          </li>
        );
      })}
    </ul>
  );
}

// Sessions a container restart stopped: resume them (claude --resume, in
// their folder and team) or forget them. Nothing restarts without a click.
function Restarted({ agent, list }) {
  const [busy, setBusy] = useState({});
  const [errors, setErrors] = useState({});
  // Sessions resumed or forgotten here leave the list at once, not with the
  // next activity report a few seconds later.
  const [gone, setGone] = useState(() => new Set());
  const act = async (verb, s) => {
    setBusy((b) => ({ ...b, [s.sessionId]: verb })); setErrors((e) => ({ ...e, [s.sessionId]: "" }));
    try {
      await api(`/api/restarted/${verb}`, { agent, session: s.sessionId });
      setGone((g) => new Set(g).add(s.sessionId));
      toast(verb === "resume" ? `Resuming “${s.title || s.sessionId}” in a new tmux window.` : `Forgot “${s.title || s.sessionId}”.`);
    }
    catch (e) { setErrors((x) => ({ ...x, [s.sessionId]: e.message })); }
    finally { setBusy((b) => ({ ...b, [s.sessionId]: "" })); }
  };
  const shown = list.filter((s) => !gone.has(s.sessionId));
  if (!shown.length) return null;
  return (
    <section data-restarted className="mb-4 flex flex-col gap-2 rounded-md border border-line bg-warning-soft/40 p-3">
      <div className="flex items-center gap-2">
        <h3 className="m-0 text-label">Stopped by restart</h3>
        <span className="flex-1" />
        {shown.length > 1 && <Button size="sm" onClick={() => shown.forEach((s) => act("resume", s))}><RotateCcw />Resume all</Button>}
      </div>
      <ul className="m-0 flex list-none flex-col gap-1.5 p-0">
        {shown.map((s) => (
          <li key={s.sessionId} className="flex flex-col gap-0.5">
            <div className="flex flex-wrap items-center gap-2 text-table">
              <span className="min-w-0 flex-1 truncate">{s.title || s.sessionId}</span>
              <span className="text-caption text-muted">{shortPath(s.cwd)}</span>
              <Button size="sm" variant="primary" disabled={!!busy[s.sessionId]} onClick={() => act("resume", s)} aria-label={`Resume ${s.title || s.sessionId}`}>
                {busy[s.sessionId] === "resume" ? <LoaderCircle className="animate-spin" /> : <RotateCcw />}Resume
              </Button>
              <Button size="sm" variant="ghost" disabled={!!busy[s.sessionId]} onClick={() => act("dismiss", s)} aria-label={`Forget ${s.title || s.sessionId}`}><X /></Button>
            </div>
            {errors[s.sessionId] && <p className="m-0 text-caption text-danger">{errors[s.sessionId]}</p>}
          </li>
        ))}
      </ul>
    </section>
  );
}

function Room({ a, theme, admin }) {
  const color = chartColor(a.agent);
  const sessions = a.sessions || [];
  const [editing, setEditing] = useState(false);
  return (
    <Card className="flex flex-col">
      <CardHeader className="border-b border-line">
        <AgentChip agent={a.agent} className="text-section" />
        {a.look?.name && <span className="font-mono text-caption text-faint" translate="no">{a.agent}</span>}
        {admin && (
          <Button variant="ghost" size="icon" className="size-7 text-muted" aria-label={`Name and icon of ${a.agent}`} title="Name and icon"
            onClick={() => setEditing(true)}><Pencil className="size-3.5" /></Button>
        )}
        {a.identity?.email && !a.local && <Badge tone="neutral" className="min-w-0 max-w-full" title="Logged in to Anthropic with this account"><span className="truncate">Anthropic · {a.identity.email}</span></Badge>}
        {/* A local agent runs on our vLLM through the broker: no Claude login. */}
        {/* A local-model agent: Claude Code on your own model server; several agents can share one server. */}
        {a.local && <Badge tone="info" title="Runs Claude Code on your own model server (Containers › Local models), not on Anthropic">Local agent · {a.model || "model unknown"}</Badge>}
        {a.connected && !a.local && !a.identity?.email && <Badge tone="warning">Not logged in</Badge>}
        <span className="flex-1" />
        {a.connected && !a.local && !a.identity?.email && (
          <Button asChild size="sm" variant="primary"><a href={termLink(a.agent, "", "/#/agents", "login")}><LogIn />Log in</a></Button>
        )}
        {a.connected
          ? <Badge tone="success">{plural(sessions.length, "session")}</Badge>
          : <Badge tone="neutral">No reports</Badge>}
        {!a.local && <Button asChild size="sm" variant="ghost"><a href={termLink(a.agent, "", "/#/agents")}><SquareTerminal />tmux</a></Button>}
        <Button asChild size="sm"><a href={`#/agents/new?agent=${encodeURIComponent(a.agent)}`}><Plus />New session</a></Button>
      </CardHeader>
      {admin && <AgentLookDialog agent={a.agent} look={a.look} open={editing} onClose={() => setEditing(false)} />}
      <CardContent className="pt-4">
        {a.restarted?.length > 0 && <Restarted agent={a.agent} list={a.restarted} />}
        <Runs runs={a.runs} />
        {!a.connected ? (
          <EmptyState icon={PlugZap} title={`No reports from ${a.agent}`}>
            Its inbox relay is not running, so this page cannot see its sessions. Rebuild the agent image once: stackctl, Containers, u.
          </EmptyState>
        ) : sessions.length === 0 ? (
          <div className="flex flex-col items-center gap-2 py-6 text-center">
            <AgentFace key={theme} mood="sleeping" color={color} size={72} />
            <h4 className="m-0 text-section">No sessions running</h4>
            <p className="m-0 text-table text-muted">Start one to give {a.agent} something to do.</p>
          </div>
        ) : (
          <div className="grid gap-3 [grid-template-columns:repeat(auto-fill,minmax(280px,1fr))]">
            {sessions.map((s) => <Desk key={`${s.pid}-${theme}`} agent={a.agent} s={s} color={color} canStop={!!a.features?.includes("interrupt")} />)}
          </div>
        )}
      </CardContent>
    </Card>
  );
}

export function AgentsPage({ activity, theme, admin = false }) {
  useTick(15000);
  const agents = activity?.agents || [];
  const all = agents.flatMap((a) => a.sessions || []);
  const busy = all.filter((s) => ["working", "background"].includes(mood(s))).length;
  const waiting = all.filter((s) => mood(s) === "waiting").length;
  const idle = all.length - busy - waiting;

  return (
    <main id="main" className="mx-auto flex w-full max-w-[1600px] flex-col gap-4 p-3 sm:p-6">
      <header className="flex flex-wrap items-end gap-x-6 gap-y-2">
        <div className="flex items-center gap-3">
          {busy > 0 ? <ThinkingOrb state="working" size={32} /> : null}
          <div>
            <h1 className="m-0 text-page-title text-balance">What the agents are doing</h1>
            <p className="m-0 text-table text-muted">
              {activity ? `${plural(busy, "session")} working · ${waiting} waiting for you · ${idle} idle` : "Asking the agents…"}
            </p>
          </div>
        </div>
      </header>
      {activity && agents.length === 0 && (
        <Card><EmptyState icon={Bot} title="No agents report yet">
          The inbox relay in each agent sends what its sessions do. It is part of the agent image: rebuild the agents once (stackctl, Containers, u).
        </EmptyState></Card>
      )}
      <div className="grid gap-4 [grid-template-columns:repeat(auto-fill,minmax(min(100%,620px),1fr))]">
        {agents.map((a) => <Room key={a.agent} a={a} theme={theme} admin={admin} />)}
      </div>
    </main>
  );
}
