import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { ArrowDown, ArrowUp, Check, ChevronDown, ChevronLeft, CircleX, Clock, MessageSquareText, Hand, LoaderCircle, PanelRight, SquareTerminal, TriangleAlert, Unplug } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { AgentChip, KindBadge, toast, useTick } from "@/components/common";
import { Markdown, Surface, FootButtons } from "@/components/a2ui";
import { CodeBlock } from "@/components/code";
import { BrowserBar, browserState, ChatImages } from "@/components/chatmedia";
import { LivePane } from "@/components/livepane";
import { currentStep, toolFor, toolWords } from "@/lib/sessions";
import { RenameTitle } from "@/components/rename";
import { StopButton } from "@/components/stop";
import { DictateButton } from "@/components/dictate";
import { sendAction, DONE } from "@/pages/Panels";
import { isLocalAgent } from "@/lib/agentlooks";
import { api, SignedOut } from "@/lib/api";
import { eventsLive, useEvent } from "@/lib/events";
import { absFmt, chatHash, compact, rel, shortPath, termLink } from "@/lib/format";

// One session's conversation (dateo ConversationThread.Page): your messages as
// brand bubbles on the right, Claude's answers as documents across the width,
// its tool steps as collapsible trace lines in words (their screenshots shown
// below them), a bar while it uses a browser, requests that wait for you
// inline, and a composer that writes into the session (its tmux pane while it
// runs; resuming it when it has ended). Route: #/chat/<agent>/<session id>?from=<page>.

const LIMIT_NOTE = "Earlier messages are not shown here; the terminal has the whole conversation.";

// Polls the transcript from the cursor on and merges what was appended.
function useConversation(agent, session, interval, onSignedOut) {
  const [state, setState] = useState({ entries: [], loaded: false, more: false, error: "" });
  const cursor = useRef(0);
  const load = useCallback(async () => {
    try {
      const d = await api(`/api/chat?agent=${encodeURIComponent(agent)}&session=${encodeURIComponent(session)}&cursor=${cursor.current}`);
      const fresh = cursor.current === 0 || d.reset;
      cursor.current = d.cursor;
      setState((s) => ({
        entries: fresh ? d.entries : (d.entries.length ? [...s.entries, ...d.entries] : s.entries),
        loaded: true, more: fresh ? d.more : s.more, error: "",
      }));
    } catch (e) {
      if (e instanceof SignedOut) { onSignedOut(); return; }
      setState((s) => ({ ...s, loaded: true, error: e.message }));
    }
  }, [agent, session, onSignedOut]);
  useEffect(() => { cursor.current = 0; setState({ entries: [], loaded: false, more: false, error: "" }); }, [agent, session]);
  useEffect(() => {
    let stop = false, t;
    const tick = async () => { await load(); if (!stop) t = setTimeout(tick, interval); };
    tick();
    return () => { stop = true; clearTimeout(t); };
  }, [load, interval]);
  return { ...state, refresh: load };
}

// Sent messages until the transcript has them. A message typed while Claude
// works waits in Claude Code's queue and reaches the transcript only when
// Claude reads it (at the next step or after the turn), so it shows here at
// once, marked as waiting. Matched by text, from a minute before it was sent.
const norm = (t) => String(t || "").replace(/\s+/g, " ").trim();
export const SENT_STALE_MS = 5 * 60 * 1000;
export function unseen(sent, entries) {
  return sent.filter((m) => !entries.some((e) => e.kind === "user" && norm(e.text) === norm(m.text)
    && (!e.ts || Date.parse(e.ts) >= m.at - 60000)));
}

function SentTurn({ m, busy, now }) {
  const stale = m.state === "sent" && now - m.at > SENT_STALE_MS;
  const note = m.state === "sending" ? "Sending…"
    : stale ? "Not in the conversation yet. Look in the terminal whether Claude got it."
    : busy ? "Queued: Claude reads it after its current step."
    : "Sent. Waiting for Claude to read it.";
  return (
    <div className="flex flex-col items-end gap-1" aria-label="Your message, not read yet">
      <div className="max-w-[min(85%,44rem)] whitespace-pre-wrap break-words rounded-lg rounded-br-sm border border-dashed border-brand bg-brand-soft px-3 py-2 text-body text-fg">{m.text}</div>
      <span className={`flex items-center gap-1 text-caption ${stale ? "text-warning" : "text-faint"}`} role="status">
        {m.state === "sending" ? <LoaderCircle className="size-3 animate-spin" aria-hidden /> : stale ? <TriangleAlert className="size-3" aria-hidden /> : <Clock className="size-3" aria-hidden />}
        {note}
      </span>
    </div>
  );
}

// Turns: a user message, or an answer (the entries until the next user message),
// whose runs of tool calls become one trace each; results attach to their call.
function turnsOf(entries) {
  const results = new Map();
  for (const e of entries) if (e.kind === "result") results.set(e.tool, e);
  const turns = [];
  let answer = null, asked = "";
  for (const e of entries) {
    if (e.kind === "result") { if (answer && e.ts) answer.end = e.ts; continue; }
    if (e.kind === "user" || e.kind === "marker") { answer = null; if (e.kind === "user") asked = e.ts || ""; turns.push(e); continue; }
    if (!answer) { answer = { kind: "answer", id: `a-${e.id}`, parts: [], model: "", tokens: { in: 0, out: 0 }, ts: e.ts, start: asked || e.ts, end: e.ts }; turns.push(answer); }
    if (e.ts) answer.end = e.ts;
    if (e.usage) { answer.tokens.in += e.usage.in; answer.tokens.out += e.usage.out; answer.model = e.model || answer.model; }
    if (e.kind === "tool") {
      const last = answer.parts[answer.parts.length - 1];
      const step = { ...e, result: results.get(e.id) };
      if (last?.kind === "steps") last.steps.push(step); else answer.parts.push({ kind: "steps", id: `s-${e.id}`, steps: [step] });
    } else answer.parts.push(e);
  }
  return turns;
}

function StepIcon({ step }) {
  if (!step.result) return <LoaderCircle className="size-3.5 shrink-0 animate-spin text-brand" aria-hidden />;
  if (step.result.error) return <TriangleAlert className="size-3.5 shrink-0 text-danger" aria-hidden />;
  return <Check className="size-3.5 shrink-0 text-success" aria-hidden />;
}

// Trace: one collapsed line naming the steps in words; open, one line per step,
// the tool's name and arguments as its details in data mono.
function Steps({ steps, live, agent, session }) {
  const running = steps.some((s) => !s.result);
  const [open, setOpen] = useState(false);
  const [detail, setDetail] = useState(null);
  const failed = steps.filter((s) => s.result?.error).length;
  const names = steps.map((s) => s.title);
  const summary = names.length > 3 ? `${names.slice(0, 2).join(" · ")} · ${names.length - 2} more steps` : names.join(" · ");
  const id = `steps-${steps[0].id}`;
  const images = steps.flatMap((s) => (s.result?.images || []).map((img) => ({ ...img, caption: s.title })));
  return (
    <div className="flex flex-col gap-1">
      <button type="button" aria-expanded={open || (live && running)} aria-controls={id} onClick={() => setOpen((o) => !o)}
        className="flex min-h-7 items-center gap-2 self-start rounded-sm text-left text-caption text-muted hover:text-fg pointer-coarse:min-h-11">
        {running && live ? <LoaderCircle className="size-3.5 shrink-0 animate-spin text-brand" aria-hidden />
          : failed ? <TriangleAlert className="size-3.5 shrink-0 text-danger" aria-hidden /> : <Check className="size-3.5 shrink-0 text-success" aria-hidden />}
        <span className={running && live ? "shimmer" : ""}>{summary}</span>
        {failed > 0 && <span className="text-danger">{failed} failed</span>}
        <ChevronDown className={`size-3.5 shrink-0 transition-transform ${open ? "rotate-180" : ""}`} aria-hidden />
      </button>
      {(open || (live && running)) && (
        <ul id={id} className="m-0 ml-1.5 flex list-none flex-col gap-1 border-l border-line p-0 pl-3">
          {steps.map((s) => (
            <li key={s.id} className="flex flex-col gap-1">
              <button type="button" className="flex items-start gap-2 text-left text-caption text-muted hover:text-fg pointer-coarse:min-h-10 pointer-coarse:items-center" aria-expanded={detail === s.id}
                onClick={() => setDetail((d) => (d === s.id ? null : s.id))}>
                <StepIcon step={s} />
                <span className={`min-w-0 break-words ${!s.result && live ? "shimmer" : ""}`}>{s.title}</span>
                {s.result?.lines > 0 && <span className="shrink-0 text-faint tabular-nums">{s.result.lines.toLocaleString()} lines</span>}
              </button>
              {s.result?.error && <p className="m-0 ml-5.5 text-caption text-danger line-clamp-3">{s.result.text}</p>}
              {detail === s.id && <StepDetail step={s} />}
            </li>
          ))}
        </ul>
      )}
      {images.length > 0 && <div className="ml-5.5 mt-1"><ChatImages agent={agent} session={session} images={images} /></div>}
    </div>
  );
}

// took: how long Claude worked on an answer, from your message to its last step.
export function took(turn) {
  const s = (Date.parse(turn.end) - Date.parse(turn.start)) / 1000;
  if (!Number.isFinite(s) || s < 1) return "";
  return s < 60 ? `${Math.round(s)}\u00a0s` : s < 3600 ? `${Math.round(s / 60)}\u00a0min` : `${Math.floor(s / 3600)}\u00a0h ${Math.round((s % 3600) / 60)}\u00a0min`;
}

function AnswerTurn({ turn, live, ongoing, agent, session }) {
  const [details, setDetails] = useState(false);
  return (
    <div className="flex flex-col gap-3">
      {turn.parts.map((p) => p.kind === "steps" ? <Steps key={p.id} steps={p.steps} live={live} agent={agent} session={session} /> : <div key={p.id} className="text-body"><Markdown text={p.text} /></div>)}
      {(turn.model || turn.tokens.out > 0) && (
        <div>
          <button type="button" aria-expanded={details} onClick={() => setDetails((d) => !d)}
            className="flex items-center gap-1.5 text-caption text-faint hover:text-muted pointer-coarse:min-h-10">
            {took(turn) && !ongoing ? `Took ${took(turn)} · ` : ""}Details <ChevronDown className={`size-3 transition-transform ${details ? "rotate-180" : ""}`} aria-hidden />
          </button>
          {details && (
            <p className="m-0 mt-1 text-caption text-faint tabular-nums">
              {[turn.model && turn.model.replace(/^claude-/, ""), `${compact(turn.tokens.in + turn.tokens.out)} tokens (${compact(turn.tokens.in)} in · ${compact(turn.tokens.out)} out)`,
                turn.ts && absFmt.format(new Date(turn.ts))].filter(Boolean).join(" · ")}
            </p>
          )}
        </div>
      )}
    </div>
  );
}

function UserTurn({ e, agent, session }) {
  return (
    <div className="flex flex-col items-end gap-1.5" data-anchor>
      {e.text && (
        <div className="max-w-[min(85%,44rem)] whitespace-pre-wrap break-words rounded-lg rounded-br-sm bg-brand px-3 py-2 text-body text-brand-ink"
          title={e.ts ? absFmt.format(new Date(e.ts)) : undefined}>{e.text}</div>
      )}
      {e.images?.length > 0 && <div className="max-w-[min(85%,44rem)]"><ChatImages agent={agent} session={session} images={e.images} label="Your picture" /></div>}
      {e.midTurn && <span className="text-caption text-faint">Read while Claude worked</span>}
    </div>
  );
}

function Marker({ text }) {
  return (
    <div role="separator" className="flex items-center gap-3 text-caption text-faint before:h-px before:min-w-4 before:flex-1 before:bg-line after:h-px after:min-w-4 after:flex-1 after:bg-line">
      <span className="text-center">{text}</span>
    </div>
  );
}

// A request of this session that waits for you, answered right here.
function Waiting({ item }) {
  const [busy, setBusy] = useState(null);
  const [error, setError] = useState("");
  return (
    <Surface key={item.id} id={item.id} messages={item.a2ui}>
      {({ body, buttons }) => (
        <section className="flex flex-col gap-3 rounded-lg border border-warning bg-surface p-4 shadow-sm" aria-label="Waits for you">
          <div className="flex items-center gap-2"><KindBadge kind={item.kind} background={item.background} open={item.openItems?.length} /><span className="text-caption text-muted">waits for you</span></div>
          {body}
          <div className="flex flex-wrap gap-2">
            <FootButtons buttons={buttons} busy={busy} onAct={async (b) => {
              setBusy(b.id); setError("");
              try { await sendAction(item.id, b); toast(`${DONE[String(b.event?.name || "").split(".").pop()] || b.label}.`); }
              catch (e) { setError(e.message); } finally { setBusy(null); }
            }} />
          </div>
          {error && <p role="alert" className="m-0 flex items-center gap-1.5 text-caption text-danger"><CircleX className="size-3.5" aria-hidden />{error}</p>}
        </section>
      )}
    </Surface>
  );
}

export function Composer({ live, act, onSend }) {
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const box = useRef(null);
  useLayoutEffect(() => { // two lines empty, growing to eight
    const el = box.current; if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(Math.max(el.scrollHeight, 48), 8 * 20 + 16)}px`;
  }, [text]);
  const outside = live && !act?.pane;
  const touch = typeof matchMedia === "function" && matchMedia("(pointer: coarse)").matches; // phones: Enter is a new line, Send sends
  const send = async () => {
    if (!text.trim() || busy || outside) return;
    setBusy(true); setError("");
    try { const r = await onSend(text); setText(""); if (r?.how === "resumed") toast("Session resumed with your message."); }
    catch (e) { setError(e.message); } finally { setBusy(false); box.current?.focus(); }
  };
  const hint = outside ? "This session runs outside tmux; write in its terminal."
    : live ? `Goes to tmux ${act?.window || act?.pane} as if typed there.` : "Claude continues this conversation in a new tmux window.";
  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex items-end gap-2 rounded-lg border border-line-strong bg-surface p-2 shadow-sm focus-within:outline-2 focus-within:outline-brand">
        <label htmlFor="chat-box" className="sr-only">Message to Claude</label>
        <textarea id="chat-box" ref={box} rows={2} value={text} disabled={outside}
          placeholder={live ? "Write to Claude…" : "Continue the conversation…"}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            // Ctrl/Cmd+Enter always sends; plain Enter too, except on phones (a new line there).
            if (e.key !== "Enter" || e.shiftKey || e.nativeEvent.isComposing) return;
            if (e.ctrlKey || e.metaKey || !touch) { e.preventDefault(); send(); }
          }}
          className="min-h-12 flex-1 resize-none border-0 bg-transparent px-1.5 py-1 text-body text-fg outline-none placeholder:text-faint" />
        <DictateButton disabled={outside || busy} onError={setError}
          onText={(t) => { setText((cur) => (cur.trim() ? `${cur.replace(/\s+$/, "")} ${t}` : t)); box.current?.focus(); }} />
        <Button variant="primary" size="icon" aria-label={live ? "Send" : "Resume and send"} title={live ? "Send (Enter or Ctrl+Enter)" : "Resume and send (Enter or Ctrl+Enter)"}
          disabled={busy || outside || !text.trim()} onClick={send}>
          {busy ? <LoaderCircle className="animate-spin" /> : <ArrowUp />}
        </Button>
      </div>
      {error ? <p role="alert" className="m-0 flex items-start gap-1.5 text-caption text-danger"><CircleX className="mt-px size-3.5 shrink-0" aria-hidden />{error}</p>
        : <p className="m-0 text-caption text-faint">{hint}{touch ? " Ctrl+Enter sends." : " Enter or Ctrl+Enter sends, Shift+Enter starts a new line."}</p>}
    </div>
  );
}

// A step's input and output as copyable code: a Bash command highlighted as
// shell, other tools' arguments as JSON, the output as text.
function StepDetail({ step: s }) {
  let input = null;
  try { input = JSON.parse(s.detail || ""); } catch { input = null; }
  const command = s.name === "Bash" && typeof input?.command === "string" ? input.command : "";
  return (
    <div className="ml-5.5 flex min-w-0 flex-col gap-2">
      {command
        ? <CodeBlock code={command} lang="bash" compact />
        : <CodeBlock code={input ? JSON.stringify(input, null, 2) : s.detail || ""} lang={input ? "json" : "text"} compact />}
      {s.result?.text && !s.result.error && <CodeBlock code={s.result.text} lang="text" compact />}
    </div>
  );
}

const PANE_KEY = "marathon.chat.pane";

export function ChatPage({ agent, session, from, activity, inbox, onSignedOut }) {
  useTick(15000);
  const agentAct = (activity?.agents || []).find((a) => a.agent === agent);
  const act = useMemo(() => agentAct?.sessions?.find((s) => s.sessionId === session), [agentAct, session]);
  const canStop = !!agentAct?.features?.includes("interrupt"); // relays from before Stop cannot
  const live = !!act;
  const onScreen = act?.status === "waiting"; // a question or dialog in its terminal
  const busy = !onScreen && (act?.status === "busy" || act?.shells > 0);
  const waiting = (inbox || []).filter((it) => it.sessionId === session && it.agent === agent && (it.kind !== "idle" || it.openItems?.length > 0));
  // Live updates say when this session changed; polling stays as the fallback.
  const { entries, loaded, more, error, refresh } = useConversation(agent, session, busy || waiting.length ? (eventsLive() ? 5000 : 2000) : live ? 5000 : 15000, onSignedOut);
  useEvent("activity", (who) => { if (who === agent) refresh(); }, 200);
  const turns = useMemo(() => turnsOf(entries), [entries]);
  const browser = useMemo(() => browserState(entries), [entries]);
  // The pane beside the chat (live browser and VM, the session's pictures and
  // files); open or closed as last time.
  const [pane, setPane] = useState(() => { try { return localStorage.getItem(PANE_KEY) === "1"; } catch { return false; } });
  const togglePane = (on) => { setPane(on); try { localStorage.setItem(PANE_KEY, on ? "1" : "0"); } catch { /* private mode */ } };
  const liveTools = live && !!browser && !browser.closed && busy;
  const title = act?.title || act?.prompt || entries.find((e) => e.kind === "user")?.text?.split("\n")[0] || "Conversation";
  // Your messages, shown at once and until the transcript has them.
  const [sent, setSent] = useState([]);
  useEffect(() => { setSent([]); }, [agent, session]);
  const pending = useMemo(() => unseen(sent, entries), [sent, entries]);
  useEffect(() => { if (pending.length < sent.length) setSent(pending); }, [pending, sent.length]);
  const now = useTick(pending.length || busy ? 5000 : 60000);

  // Scroll: open at the last question; follow new text only while at the end.
  const scroller = useRef(null);
  const [atEnd, setAtEnd] = useState(true);
  const opened = useRef(false);
  useEffect(() => { opened.current = false; }, [agent, session]);
  useLayoutEffect(() => {
    const el = scroller.current; if (!el || !loaded) return;
    if (!opened.current && entries.length) {
      opened.current = true;
      const anchors = el.querySelectorAll("[data-anchor]");
      const last = anchors[anchors.length - 1];
      el.scrollTop = last ? Math.max(0, last.offsetTop - el.offsetTop - 48) : el.scrollHeight;
      return;
    }
    if (atEnd) el.scrollTop = el.scrollHeight;
  }, [entries, waiting.length, pending.length, loaded, atEnd]);
  const onScroll = () => { const el = scroller.current; setAtEnd(el.scrollHeight - el.scrollTop - el.clientHeight < 40); };

  const onSend = async (text) => {
    const id = `${Date.now()}-${Math.random()}`;
    setSent((xs) => [...xs, { id, text, at: Date.now(), state: "sending" }]);
    try {
      const r = await api("/api/chat/send", { agent, session, text });
      setSent((xs) => xs.map((m) => (m.id === id ? { ...m, state: "sent" } : m)));
      setAtEnd(true);
      setTimeout(refresh, 1200);
      return r;
    } catch (e) {
      setSent((xs) => xs.filter((m) => m.id !== id)); // the text stays in the box, with the error
      throw e;
    }
  };
  const state = !live ? { tone: "neutral", word: "Ended" }
    : waiting.some((it) => it.kind === "interrupted") ? { tone: "danger", word: "Interrupted", Icon: Unplug }
    : waiting.length || onScreen ? { tone: "warning", word: "Needs you", Icon: Hand }
    : busy ? { tone: "info", word: "Working", Icon: LoaderCircle } : { tone: "success", word: "Idle" };

  return (
    <main id="main" className={`mx-auto flex h-[calc(100dvh-var(--top-h))] w-full ${pane ? "max-w-[1760px]" : "max-w-[960px]"}`}>
     <div className="mx-auto flex h-full min-w-0 max-w-[960px] flex-1 flex-col">
      <header className="flex items-center gap-2 border-b border-line px-2 py-1.5 sm:flex-wrap sm:gap-x-3 sm:gap-y-1 sm:px-6 sm:py-2.5">
        <Button asChild variant="ghost" size="icon" className="shrink-0">
          {/* Back to where the conversation was opened from; without that, its session's details. */}
          <a href={from || `#/sessions/s/${agent}/${session}`} aria-label={from ? "Back" : "Session details"} title={from ? "Back" : "Session details"}><ChevronLeft /></a>
        </Button>
        <div className="flex min-w-0 flex-1 flex-col sm:flex-row sm:items-center sm:gap-3">
          <h1 className="m-0 flex min-w-0 flex-col text-table font-semibold sm:order-2 sm:flex-1 sm:text-section">
            <RenameTitle agent={agent} session={session} title={title} />
            {currentStep(act) && <span className="truncate text-caption font-normal text-muted" title={currentStep(act)}>{currentStep(act)}</span>}
          </h1>
          <span className="flex min-w-0 items-center gap-2 text-caption sm:order-1">
            <AgentChip agent={agent} />
            {act?.cwd && <span className="truncate text-data text-faint sm:hidden" translate="no">{shortPath(act.cwd)}</span>}
          </span>
        </div>
        <Badge tone={state.tone} className="shrink-0">{state.Icon && <state.Icon className={state.word === "Working" ? "animate-spin" : ""} aria-hidden />}<span className="max-[380px]:sr-only">{state.word}</span></Badge>
        {act?.pane && !isLocalAgent(agent) && (
          <Button asChild size="icon" variant="ghost" className="shrink-0 sm:hidden"><a href={termLink(agent, act.pane, `/${chatHash(agent, session, from)}`)} aria-label="Terminal" title="Terminal"><SquareTerminal /></a></Button>
        )}
        {act?.pane && !isLocalAgent(agent) && (
          <Button asChild size="sm" className="shrink-0 max-sm:hidden"><a href={termLink(agent, act.pane, `/${chatHash(agent, session, from)}`)}><SquareTerminal />Terminal</a></Button>
        )}
        <Button size="icon" variant={pane ? "primary" : "ghost"} className="relative shrink-0" aria-pressed={pane} aria-label="Live view and session" title="Live view and session: browser, VM, pictures, files"
          onClick={() => togglePane(!pane)}>
          <PanelRight />
          {liveTools && !pane && <span className="absolute right-1 top-1 size-2 animate-pulse rounded-full bg-success" aria-hidden />}
        </Button>
        {act?.cwd && <span className="basis-full truncate text-data text-faint max-sm:hidden" translate="no">{shortPath(act.cwd)}</span>}
      </header>

      <BrowserBar agent={agent} session={session} state={browser} live={live} />

      <div className="relative min-h-0 flex-1">
        <div ref={scroller} onScroll={onScroll} tabIndex={0} role="region" aria-label="Conversation" className="h-full overflow-y-auto px-3 py-4 sm:px-6">
          <div role="log" aria-live="polite" aria-relevant="additions" aria-busy={busy || undefined} className="flex flex-col gap-5">
            {!loaded && <p className="m-0 text-table text-muted">Reading the conversation…</p>}
            {error && (
              <div role="alert" className="flex items-start gap-2.5 rounded-md bg-danger-soft px-3 py-2.5 text-table">
                <CircleX className="mt-px size-4 shrink-0 text-danger" aria-hidden /><p className="m-0">{error}</p>
              </div>
            )}
            {loaded && !error && entries.length === 0 && <p className="m-0 text-table text-muted">No messages yet. Write the first one below.</p>}
            {more && <Marker text={LIMIT_NOTE} />}
            {turns.map((t, i) => t.kind === "user" ? <UserTurn key={t.id} e={t} agent={agent} session={session} />
              : t.kind === "marker" ? <Marker key={t.id} text={t.text} />
              : <AnswerTurn key={t.id} turn={t} live={live && busy} ongoing={live && busy && i === turns.length - 1} agent={agent} session={session} />)}
            {live && busy && !waiting.length && (
              <div className="flex items-center gap-2 text-caption text-muted">
                <LoaderCircle className="size-3.5 shrink-0 animate-spin text-brand" aria-hidden />
                <span className="shimmer min-w-0 flex-1 truncate">{act.tool ? `${toolWords(act.tool)}…${toolFor(act.tool, now) ? ` ${toolFor(act.tool, now)}` : ""}` : act.shells > 0 ? "Waiting for background shells…" : "Thinking…"}</span>
                {canStop && act.status === "busy" && act.pane && <StopButton agent={agent} session={session} className="shrink-0" />}
              </div>
            )}
            {pending.map((m) => <SentTurn key={m.id} m={m} busy={live && busy} now={now} />)}
            {waiting.map((it) => <Waiting key={it.id} item={it} />)}
          </div>
        </div>
        <div className="absolute bottom-3 right-3 flex flex-col gap-2 sm:right-6">
          {/* Back to your previous message (above what is on screen), and down to the latest. */}
          {turns.filter((t) => t.kind === "user").length > 1 && <Button size="icon" aria-label="Your previous message" title="Your previous message"
            className="rounded-md bg-surface shadow-md" onClick={() => {
              const el = scroller.current;
              const top = el.scrollTop + el.offsetTop - 8;
              const mine = [...el.querySelectorAll("[data-anchor]")].filter((a) => a.offsetTop < top);
              const prev = mine[mine.length - 1];
              if (prev) el.scrollTop = Math.max(0, prev.offsetTop - el.offsetTop - 16);
            }}>
            <MessageSquareText />
          </Button>}
          {!atEnd && (
            <Button size="icon" aria-label="Jump to the latest message" title="Jump to the latest message"
              className="rounded-md bg-surface shadow-md"
              onClick={() => { const el = scroller.current; el.scrollTop = el.scrollHeight; }}>
              <ArrowDown />
            </Button>
          )}
        </div>
      </div>

      <div className="border-t border-line px-3 pt-3 pb-safe sm:px-6">
        <Composer live={live} act={act} onSend={onSend} />
        {act?.since && <p className="m-0 mt-1 text-right text-caption text-faint max-sm:hidden">Last activity {rel(new Date(act.since * 1000))} ago</p>}
      </div>
     </div>
      {pane && (
        <div className="border-line max-lg:fixed max-lg:right-0 max-lg:left-(--nav-w) max-lg:bottom-0 max-lg:top-(--top-h) max-lg:z-40 lg:w-[min(46vw,780px)] lg:shrink-0 lg:border-l">
          <LivePane key={`${agent}/${session}`} agent={agent} session={session} entries={entries} live={live} cwd={act?.cwd || ""} onClose={() => togglePane(false)} />
        </div>
      )}
    </main>
  );
}
