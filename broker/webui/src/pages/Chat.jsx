import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { ArrowDown, ArrowUp, Check, ChevronDown, ChevronLeft, CircleX, Clock, FileText, MessageSquareText, LoaderCircle, PanelRight, Paperclip, SquareTerminal, TriangleAlert, X } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Tip } from "@/components/ui/tooltip";
import { AgentChip, KindBadge, StateBadge, toast, useTick, useToastDock } from "@/components/common";
import { BrokerBanner } from "@/components/brokerbanner";
import { RegionState, RefreshFailed } from "@/components/ui/region-state";
import { sessionState } from "@/lib/sessionstate";
import { Markdown, Surface, FootButtons } from "@/components/a2ui";
import { CodeBlock } from "@/components/code";
import { BrowserBar, browserState, ChatImages } from "@/components/chatmedia";
import { LivePane } from "@/components/livepane";
import { useTranscript } from "@/lib/transcript";
import { currentStep, toolFor, toolWords } from "@/lib/sessions";
import { RenameTitle } from "@/components/rename";
import { StopButton } from "@/components/stop";
import { DictateButton } from "@/components/dictate";
import { useDiscard } from "@/components/discard";
import { PANE_WIDTH, PaneResizer } from "@/components/resize";
import { sendAction, DONE } from "@/pages/Panels";
import { isLocalAgent } from "@/lib/agentlooks";
import { api, SignedOut } from "@/lib/api";
import { eventsLive, useEvent } from "@/lib/events";
import { absFmt, chatHash, compact, rel, shortPath, termLink } from "@/lib/format";
import { viewerHref } from "@/lib/agentlinks";
import { bytes } from "@/lib/artifacts";
import { MAX_FILES, UPLOAD_MAX, UPLOAD_MAX_WORDS, composeMessage, fileToBase64, filesFrom, hasFiles, isImage, splitAttached } from "@/lib/uploads";
import { backClick, useBackLayer, useMedia } from "@/lib/history";

// One session's conversation (dateo ConversationThread.Page): your messages as
// brand bubbles on the right, Claude's answers as documents across the width,
// its tool steps as collapsible trace lines in words (their screenshots shown
// below them), a bar while it uses a browser, requests that wait for you
// inline, and a composer that writes into the session (its tmux pane while it
// runs; resuming it when it has ended). Route: #/chat/<agent>/<session id>?from=<page>.

const LIMIT_NOTE = "Earlier messages are not shown here; the terminal has the whole conversation.";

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

// The files a message names ("Attached: <path>" lines), as chips that open
// the file viewer.
function AttachedFiles({ files, agent, tone = "brand" }) {
  if (!files.length) return null;
  return (
    <ul aria-label="Attached files" className="m-0 flex max-w-[min(85%,44rem)] list-none flex-wrap justify-end gap-1.5 p-0">
      {files.map((f) => (
        <li key={f.path}>
          <a href={viewerHref(agent, f.path)} target="_blank" rel="noreferrer" title={f.path}
            className={`flex max-w-[16rem] items-center gap-1.5 rounded-md border px-2 py-1 text-caption no-underline ${tone === "brand" ? "border-brand bg-brand-soft text-fg" : "border-line bg-surface text-fg"}`}>
            <FileText className="size-3.5 shrink-0" aria-hidden /><span className="truncate">{f.name}</span>
          </a>
        </li>
      ))}
    </ul>
  );
}

function SentTurn({ m, busy, now, agent }) {
  const { text, files } = splitAttached(m.text);
  const stale = m.state === "sent" && now - m.at > SENT_STALE_MS;
  const note = m.state === "sending" ? "Sending…"
    : stale ? "Not in the conversation yet. Look in the terminal whether the agent got it."
    : busy ? "Queued: the agent reads it after its current step."
    : "Sent. Waiting for the agent to read it.";
  return (
    <div className="flex flex-col items-end gap-1" aria-label="Your message, not read yet">
      {text && <div className="max-w-[min(85%,44rem)] whitespace-pre-wrap break-words rounded-lg rounded-br-sm border border-dashed border-brand bg-brand-soft px-3 py-2 text-body text-fg">{text}</div>}
      <AttachedFiles files={files} agent={agent} tone="plain" />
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
        className="flex min-h-7 items-center gap-2 self-start rounded-sm text-left text-caption text-muted hover:text-fg pointer-coarse:min-h-target-touch">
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
              <button type="button" className="flex items-start gap-2 text-left text-caption text-muted hover:text-fg pointer-coarse:min-h-target-touch pointer-coarse:items-center" aria-expanded={detail === s.id}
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
      {turn.parts.map((p) => p.kind === "steps" ? <Steps key={p.id} steps={p.steps} live={live} agent={agent} session={session} /> : <div key={p.id} className="text-body"><Markdown text={p.text} agent={agent} /></div>)}
      {(turn.model || turn.tokens.out > 0) && (
        <div>
          <button type="button" aria-expanded={details} onClick={() => setDetails((d) => !d)}
            className="flex items-center gap-1.5 text-caption text-faint hover:text-muted pointer-coarse:min-h-target-touch">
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
  const { text, files } = splitAttached(e.text);
  return (
    <div className="flex flex-col items-end gap-1.5" data-anchor>
      {text && (
        <div className="max-w-[min(85%,44rem)] whitespace-pre-wrap break-words rounded-lg rounded-br-sm bg-brand px-3 py-2 text-body text-brand-ink"
          title={e.ts ? absFmt.format(new Date(e.ts)) : undefined}>{text}</div>
      )}
      <AttachedFiles files={files} agent={agent} />
      {e.images?.length > 0 && <div className="max-w-[min(85%,44rem)]"><ChatImages agent={agent} session={session} images={e.images} label="Your picture" /></div>}
      {e.midTurn && <span className="text-caption text-faint">Read while the agent worked</span>}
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

// ASK_GRACE: a request that shows up this soon after the conversation opened
// (its list loads apart from the transcript) still gets scrolled to.
const ASK_GRACE = 5000;

// scrollPlan picks where the conversation scrolls on a change: "ask" (a waiting
// request not scrolled to yet, when opening, just after, or while at the end),
// "anchor" (your last message, when opening), "end" (following new text), or null.
export function scrollPlan({ opening, ask, askSeen, atEnd, fresh }) {
  if (ask && ask !== askSeen && (opening || fresh || atEnd)) return "ask";
  if (opening) return "anchor";
  return atEnd ? "end" : null;
}

// scrollToTop puts node's top gap pixels below the top of the scrolling el.
function scrollToTop(el, node, gap) {
  el.scrollTop = Math.max(0, node.getBoundingClientRect().top - el.getBoundingClientRect().top + el.scrollTop - gap);
}

// A request of this session that waits for you, answered right here.
function Waiting({ item }) {
  const [busy, setBusy] = useState(null);
  const [error, setError] = useState("");
  return (
    <Surface key={item.id} id={item.id} messages={item.a2ui} agent={item.agent}>
      {({ body, buttons }) => (
        <section className="flex flex-col gap-3 rounded-lg border border-warning bg-surface p-4 shadow-sm" aria-label="Waits for you" data-waiting={item.id}>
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

// A file of the message being written: uploading, ready (with its path in
// the agent) or failed.
function FileChip({ f, onRemove }) {
  return (
    <li data-file={f.state} className={`flex max-w-[15rem] min-w-0 items-center max-sm:max-w-[calc(50%-0.2rem)] gap-2 rounded-md border py-1 pr-1 pl-1 text-caption ${f.state === "error" ? "border-danger bg-danger-soft" : "border-line bg-sunken"}`}>
      {f.preview ? <img src={f.preview} alt="" className="size-9 shrink-0 rounded-sm object-cover" />
        : <span className="flex size-9 shrink-0 items-center justify-center rounded-sm bg-surface"><FileText className="size-4 text-muted" aria-hidden /></span>}
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="truncate text-fg" title={f.name}>{f.name}</span>
        <span className={f.state === "error" ? "truncate text-danger" : "text-muted"} title={f.error || undefined}>
          {f.state === "uploading" ? "Uploading…" : f.state === "error" ? f.error : bytes(f.size)}
        </span>
      </span>
      {f.state === "uploading" ? <LoaderCircle className="size-4 shrink-0 animate-spin text-brand" aria-hidden />
        : <Tip label="Remove"><Button size="icon" variant="ghost" aria-label={`Remove ${f.name}`} className="size-6 shrink-0" onClick={onRemove}><X /></Button></Tip>}
    </li>
  );
}

// stop: {agent, session} while the agent works and can be stopped: Send
// becomes Stop while the box is empty (dateo ConversationThread); a message
// typed meanwhile still goes with Send (Claude Code queues it).
export function Composer({ live, act, onSend, onUpload, canUpload = false, dropRef, stop = null }) {
  const [text, setText] = useState("");
  const [files, setFiles] = useState([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [micWhy, setMicWhy] = useState(""); // why dictation cannot work here, if it is on
  const box = useRef(null);
  const picker = useRef(null);
  useLayoutEffect(() => { // two lines empty, growing to eight
    const el = box.current; if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(Math.max(el.scrollHeight, 48), 8 * 20 + 16)}px`;
  }, [text]);
  const previews = useRef(new Set());
  useEffect(() => () => { for (const u of previews.current) URL.revokeObjectURL?.(u); }, []);
  const outside = live && !act?.pane;
  const uploads = canUpload && !outside && !!onUpload;
  const touch = typeof matchMedia === "function" && matchMedia("(pointer: coarse)").matches; // phones: Enter is a new line, Send sends

  const patch = (id, change) => setFiles((xs) => xs.map((f) => (f.id === id ? { ...f, ...change } : f)));
  const addFiles = (list) => {
    if (!uploads) { if (list.length) setError(outside ? "This session runs outside marathon's terminal; files cannot go to it from here." : "This agent cannot take files yet: rebuild its image once (Containers, Update)."); return; }
    setError("");
    const room = MAX_FILES - files.length;
    if (list.length > room) setError(`At most ${MAX_FILES} files per message.`);
    for (const file of list.slice(0, Math.max(room, 0))) {
      const id = `${Date.now()}-${Math.random()}`;
      let preview = "";
      if (isImage(file) && typeof URL.createObjectURL === "function") { preview = URL.createObjectURL(file); previews.current.add(preview); }
      const f = { id, name: file.name || "file", size: file.size, type: file.type, preview, state: "uploading" };
      if (file.size > UPLOAD_MAX) { setFiles((xs) => [...xs, { ...f, state: "error", error: `larger than ${UPLOAD_MAX_WORDS}` }]); continue; }
      setFiles((xs) => [...xs, f]);
      onUpload(file).then((r) => patch(id, { state: "ready", path: r.path }), (e) => patch(id, { state: "error", error: e.message || "upload failed" }));
    }
  };
  if (dropRef) dropRef.current = addFiles;
  const remove = (f) => {
    if (f.preview) { URL.revokeObjectURL?.(f.preview); previews.current.delete(f.preview); }
    setFiles((xs) => xs.filter((x) => x.id !== f.id));
  };

  const uploading = files.some((f) => f.state === "uploading");
  const ready = files.filter((f) => f.state === "ready");
  const canSend = !busy && !outside && !uploading && (!!text.trim() || ready.length > 0);
  // Back with a message typed and not sent asks first (Keep editing, Discard).
  const { dialog } = useDiscard(!busy && (!!text.trim() || ready.length > 0), () => {},
    { title: "Discard your message?", text: "It has not been sent to the agent and is lost when you leave." });
  const send = async () => {
    if (!canSend) return;
    setBusy(true); setError("");
    try {
      const r = await onSend(composeMessage(text, ready));
      setText("");
      for (const f of files) if (f.preview) { URL.revokeObjectURL?.(f.preview); previews.current.delete(f.preview); }
      setFiles([]);
      if (r?.how === "resumed") toast("Session resumed with your message.");
    } catch (e) { setError(e.message); } finally { setBusy(false); box.current?.focus(); }
  };
  const hint = outside ? "This session runs outside marathon's terminal; write in its own terminal."
    : live ? "Goes to the session's terminal as if typed there." : "The agent continues this conversation in a new terminal window.";
  // Why a control is off, said in the line under the box (a tooltip cannot
  // show on a disabled button, nor on a phone).
  const why = uploading ? "Send waits until the files are uploaded."
    : files.length >= MAX_FILES ? `At most ${MAX_FILES} files per message.` : "";
  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex flex-col gap-2 rounded-lg border border-line-strong bg-surface p-2 shadow-sm focus-within:focus-ring">
        {files.length > 0 && <ul aria-label="Files for this message" className="m-0 flex list-none flex-wrap gap-1.5 p-0">{files.map((f) => <FileChip key={f.id} f={f} onRemove={() => remove(f)} />)}</ul>}
        <div className="flex items-end gap-2">
          {uploads && (
            <>
              <input ref={picker} type="file" multiple hidden data-testid="file-input"
                onChange={(e) => { addFiles([...(e.target.files || [])]); e.target.value = ""; }} />
              <Tip label="Add photos or files"><Button size="icon" variant="ghost" aria-label="Add photos or files" aria-describedby="chat-hint"
                disabled={busy || files.length >= MAX_FILES} onClick={() => picker.current?.click()}>
                <Paperclip />
              </Button></Tip>
            </>
          )}
          <label htmlFor="chat-box" className="sr-only">Message to the agent</label>
          <textarea id="chat-box" ref={box} rows={2} value={text} disabled={outside}
            placeholder={live ? "Write to the agent…" : "Continue the conversation…"}
            onChange={(e) => setText(e.target.value)}
            onPaste={(e) => { const list = filesFrom(e.clipboardData); if (list.length) { e.preventDefault(); addFiles(list); } }}
            onKeyDown={(e) => {
              // Ctrl/Cmd+Enter always sends; plain Enter too, except on phones (a new line there).
              if (e.key !== "Enter" || e.shiftKey || e.nativeEvent.isComposing) return;
              if (e.ctrlKey || e.metaKey || !touch) { e.preventDefault(); send(); }
            }}
            className="min-h-12 flex-1 resize-none border-0 bg-transparent px-1.5 py-1 text-body text-fg outline-none placeholder:text-faint" />
          <DictateButton disabled={outside || busy} onError={setError} onProblem={setMicWhy} describedBy="chat-hint"
            onText={(t) => { setText((cur) => (cur.trim() ? `${cur.replace(/\s+$/, "")} ${t}` : t)); box.current?.focus(); }} />
          {stop && !busy && !uploading && !text.trim() && !files.length
            ? <StopButton agent={stop.agent} session={stop.session} icon onError={setError} />
            : (
              <Tip label={live ? "Send" : "Resume and send"} kbd={touch ? "Ctrl+Enter" : "Enter"}><Button variant="primary" size="icon" aria-label={live ? "Send" : "Resume and send"} aria-describedby="chat-hint"
                disabled={!canSend} onClick={send}>
                {busy || uploading ? <LoaderCircle className="animate-spin" /> : <ArrowUp />}
              </Button></Tip>
            )}
        </div>
      </div>
      {error ? <p role="alert" className="m-0 flex items-start gap-1.5 text-caption text-danger"><CircleX className="mt-px size-3.5 shrink-0" aria-hidden />{error}</p>
        : <p id="chat-hint" className="m-0 text-caption text-faint">
          {why && <span className="text-muted">{why} </span>}
          {hint}{touch ? " Ctrl+Enter sends." : " Enter or Ctrl+Enter sends, Shift+Enter starts a new line."}
          {uploads ? ` Files up to ${UPLOAD_MAX_WORDS} each${touch ? "" : "; drop or paste them to add them"}.` : ""}
          {micWhy && ` Dictation is off here: ${micWhy}`}
        </p>}
      {dialog}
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
  const { entries, loaded, more, error, refresh } = useTranscript(agent, session, busy || waiting.length ? (eventsLive() ? 5000 : 2000) : live ? 5000 : 15000, onSignedOut);
  useEvent("activity", (who) => { if (who === agent) refresh(); }, 200);
  const turns = useMemo(() => turnsOf(entries), [entries]);
  const browser = useMemo(() => browserState(entries), [entries]);
  // The pane beside the chat (live browser and VM, the session's pictures and
  // files); open or closed as last time.
  const [pane, setPane] = useState(() => { try { return localStorage.getItem(PANE_KEY) === "1"; } catch { return false; } });
  const togglePane = (on) => { setPane(on); try { localStorage.setItem(PANE_KEY, on ? "1" : "0"); } catch { /* private mode */ } };
  // Below 1024px the pane lies over the conversation: Back closes it.
  const paneOver = useMedia("(max-width: 1023.98px)");
  useBackLayer(pane && paneOver, () => togglePane(false));
  const liveTools = live && !!browser && !browser.closed && busy;
  const title = act?.title || act?.prompt || entries.find((e) => e.kind === "user")?.text?.split("\n")[0] || "Conversation";
  // Your messages, shown at once and until the transcript has them.
  const [sent, setSent] = useState([]);
  useEffect(() => { setSent([]); }, [agent, session]);
  const pending = useMemo(() => unseen(sent, entries), [sent, entries]);
  useEffect(() => { if (pending.length < sent.length) setSent(pending); }, [pending, sent.length]);
  const now = useTick(pending.length || busy ? 5000 : 60000);

  // Scroll: open at a request that waits for you (its border at the top), else
  // at your last message; follow new text only while at the end.
  const scroller = useRef(null);
  const [atEnd, setAtEnd] = useState(true);
  const opened = useRef(0); // when the conversation was first shown (ms), 0 before
  const askSeen = useRef(null); // the waiting request scrolled to last
  useEffect(() => { opened.current = 0; askSeen.current = null; }, [agent, session]);
  useLayoutEffect(() => {
    const el = scroller.current; if (!el || !loaded) return;
    const ask = el.querySelector("[data-waiting]");
    const plan = scrollPlan({
      opening: !opened.current && entries.length > 0, ask: ask?.dataset.waiting || null,
      askSeen: askSeen.current, atEnd, fresh: Date.now() - opened.current < ASK_GRACE,
    });
    if (plan === "ask") {
      opened.current ||= Date.now();
      askSeen.current = ask.dataset.waiting;
      scrollToTop(el, ask, 8);
    } else if (plan === "anchor") {
      opened.current = Date.now();
      const anchors = el.querySelectorAll("[data-anchor]");
      const last = anchors[anchors.length - 1];
      if (last) scrollToTop(el, last, 48); else el.scrollTop = el.scrollHeight;
    } else if (plan === "end") {
      el.scrollTop = el.scrollHeight;
    }
  }, [entries, waiting.length, pending.length, loaded, atEnd]);
  const onScroll = () => { const el = scroller.current; setAtEnd(el.scrollHeight - el.scrollTop - el.clientHeight < 40); };

  const toastDock = useToastDock(); // toasts sit above the composer, never over it
  const canUpload = !!agentAct?.features?.includes("uploads"); // relays from before uploads cannot
  const onUpload = async (file) => api("/api/chat/upload", { agent, session, name: file.name || "file", data: await fileToBase64(file) });
  // Files dropped anywhere on the conversation go to the composer.
  const dropRef = useRef(null);
  const [dragging, setDragging] = useState(false);
  const drag = {
    onDragEnter: (e) => { if (hasFiles(e.dataTransfer)) { e.preventDefault(); setDragging(true); } },
    onDragOver: (e) => { if (hasFiles(e.dataTransfer)) { e.preventDefault(); e.dataTransfer.dropEffect = "copy"; } },
    onDragLeave: (e) => { if (!e.currentTarget.contains(e.relatedTarget)) setDragging(false); },
    onDrop: (e) => { if (!hasFiles(e.dataTransfer)) return; e.preventDefault(); setDragging(false); dropRef.current?.(filesFrom(e.dataTransfer)); },
  };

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
  // The inbox may know of a request before the next activity report does.
  const state = sessionState(act && !act.waiting && waiting.length ? { ...act, waiting: waiting[0].kind, waitingOpen: waiting[0].openItems?.length || 0 } : act, { live });

  // A reading column of 960px that starts at the page's left edge, like every page (F28).
  return (
    <main id="main" className={`flex h-[calc(100dvh-var(--top-h))] w-full ${pane ? "max-w-[1760px]" : "max-w-[960px]"}`}>
     <div className="relative flex h-full min-w-0 max-w-[960px] flex-1 flex-col" {...drag}>
      {dragging && (
        <div aria-hidden className="pointer-events-none absolute inset-2 z-overlay flex items-center justify-center rounded-lg border-2 border-dashed border-brand bg-brand-soft/80 text-section text-brand">
          {canUpload && (!live || act?.pane) ? "Drop to add to your message" : "This session cannot take files"}
        </div>
      )}
      <header className="flex items-center gap-2 border-b border-line px-2 py-1.5 sm:flex-wrap sm:gap-x-3 sm:gap-y-1 sm:px-6 sm:py-2.5">
        {/* Back to where the conversation was opened from; without that, its session's details. */}
        <Tip label={from ? "Back" : "Session details"}><Button asChild variant="ghost" size="icon" className="shrink-0">
          <a href={from || `#/sessions/s/${agent}/${session}`} onClick={from ? backClick(from) : undefined} aria-label={from ? "Back" : "Session details"}><ChevronLeft /></a>
        </Button></Tip>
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
        <StateBadge st={state} compact className="shrink-0" />
        {act?.pane && !isLocalAgent(agent) && (
          <Tip label="Terminal"><Button asChild size="icon" variant="ghost" className="shrink-0 sm:hidden"><a href={termLink(agent, act.pane, `/${chatHash(agent, session, from)}`)} aria-label="Terminal"><SquareTerminal /></a></Button></Tip>
        )}
        {act?.pane && !isLocalAgent(agent) && (
          <Button asChild size="sm" className="shrink-0 max-sm:hidden"><a href={termLink(agent, act.pane, `/${chatHash(agent, session, from)}`)}><SquareTerminal />Terminal</a></Button>
        )}
        <Tip label="Live view and session: browser, VM, pictures, files"><Button size="icon" variant={pane ? "primary" : "ghost"} className="relative shrink-0" aria-pressed={pane} aria-label="Live view and session"
          onClick={() => togglePane(!pane)}>
          <PanelRight />
          {liveTools && !pane && <span className="absolute right-1 top-1 size-2 rounded-full bg-success" aria-hidden />}
        </Button></Tip>
        {act?.cwd && <span className="basis-full truncate text-data text-faint max-sm:hidden" translate="no">{shortPath(act.cwd)}</span>}
      </header>

      <BrokerBanner className="mx-3 mt-2 sm:mx-6" />
      <BrowserBar agent={agent} session={session} state={browser} live={live} />

      <div className="relative min-h-0 flex-1">
        <div ref={scroller} onScroll={onScroll} tabIndex={0} role="region" aria-label="Conversation" className="h-full overflow-y-auto px-3 py-4 sm:px-6">
          <div role="log" aria-live="polite" aria-relevant="additions" aria-busy={busy || undefined} className="flex flex-col gap-5">
            {!loaded && <RegionState status="loading" object="messages" />}
            {error && (entries.length ? <RefreshFailed error={error} /> : <RegionState status="error" object="messages" error={error} onRetry={refresh} />)}
            {loaded && !error && entries.length === 0 && <p className="m-0 text-table text-muted">No messages yet. Write the first one below.</p>}
            {more && <Marker text={LIMIT_NOTE} />}
            {turns.map((t, i) => t.kind === "user" ? <UserTurn key={t.id} e={t} agent={agent} session={session} />
              : t.kind === "marker" ? <Marker key={t.id} text={t.text} />
              : <AnswerTurn key={t.id} turn={t} live={live && busy} ongoing={live && busy && i === turns.length - 1} agent={agent} session={session} />)}
            {live && busy && !waiting.length && !(error && !entries.length) && (
              <div className="flex items-center gap-2 text-caption text-muted">
                <LoaderCircle className="size-3.5 shrink-0 animate-spin text-brand" aria-hidden />
                <span className="shimmer min-w-0 flex-1 truncate">{act.tool ? `${toolWords(act.tool)}…${toolFor(act.tool, now) ? ` ${toolFor(act.tool, now)}` : ""}` : act.shells > 0 ? "Waiting for background shells…" : "Thinking…"}</span>
              </div>
            )}
            {pending.map((m) => <SentTurn key={m.id} m={m} busy={live && busy} now={now} agent={agent} />)}
            {waiting.map((it) => <Waiting key={it.id} item={it} />)}
          </div>
        </div>
        <div className="absolute bottom-3 right-3 flex flex-col gap-2 sm:right-6">
          {/* Back to your previous message (above what is on screen), and down to the latest. */}
          {turns.filter((t) => t.kind === "user").length > 1 && <Tip label="Your previous message" side="left"><Button size="icon" aria-label="Your previous message"
            className="rounded-md bg-surface shadow-md" onClick={() => {
              const el = scroller.current;
              const top = el.scrollTop + el.offsetTop - 8;
              const mine = [...el.querySelectorAll("[data-anchor]")].filter((a) => a.offsetTop < top);
              const prev = mine[mine.length - 1];
              if (prev) el.scrollTop = Math.max(0, prev.offsetTop - el.offsetTop - 16);
            }}>
            <MessageSquareText />
          </Button></Tip>}
          {!atEnd && (
            <Tip label="Jump to the latest message" side="left"><Button size="icon" aria-label="Jump to the latest message"
              className="rounded-md bg-surface shadow-md"
              onClick={() => { const el = scroller.current; el.scrollTop = el.scrollHeight; }}>
              <ArrowDown />
            </Button></Tip>
          )}
        </div>
      </div>

      <div ref={toastDock} className="relative border-t border-line px-safe-3 pt-3 pb-safe sm:px-6">
        <Composer live={live} act={act} onSend={onSend} onUpload={onUpload} canUpload={canUpload} dropRef={dropRef}
          stop={canStop && act?.status === "busy" && act.pane ? { agent, session } : null} />
        {act?.since && <p className="m-0 mt-1 text-right text-caption text-faint max-sm:hidden">Last activity {rel(new Date(act.since * 1000))} ago</p>}
      </div>
     </div>
      {pane && (
        <div className="border-line max-lg:fixed max-lg:right-0 max-lg:left-(--nav-w) max-lg:bottom-0 max-lg:top-(--top-h) max-lg:z-sheet lg:relative lg:w-(--live-pane-w) lg:shrink-0 lg:border-l">
          <PaneResizer label="Resize the pane" cssVar={PANE_WIDTH.cssVar} storageKey={PANE_WIDTH.storageKey} className="max-lg:hidden" />
          <LivePane key={`${agent}/${session}`} agent={agent} session={session} entries={entries} live={live} cwd={act?.cwd || ""} onClose={() => togglePane(false)} />
        </div>
      )}
    </main>
  );
}
