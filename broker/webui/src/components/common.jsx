import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { createPortal } from "react-dom";
import { Clock, Hand, Sparkles, Hourglass, ListChecks, LoaderCircle, MessageCircleQuestion, CircleX, CircleCheck, Info, Unplug, X } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { agentNumber } from "@/lib/format";
import { useAgentLook } from "@/lib/agentlooks";
import { BRAND_ICONS } from "@/lib/brandicons";

// AgentChip: an agent as its colour and name, or its icon and the name set on
// the Agents page (or AGENT_N_LABEL); the id (claude-1) is then the tooltip.
export function AgentChip({ agent, className = "" }) {
  const look = useAgentLook(agent);
  const icon = BRAND_ICONS[look.icon];
  return (
    <span className={`inline-flex items-center gap-1.5 whitespace-nowrap ${className}`} translate="no" title={look.name ? agent : undefined}>
      {icon ? <BrandIcon id={look.icon} className="size-[1.1em] shrink-0" />
        : <i className="size-2.5 shrink-0 rounded-[2px]" style={{ background: `var(--chart-${agentNumber(agent)})` }} />}
      <span className="text-fg">{look.name || agent}</span>
    </span>
  );
}

// BrandIcon: one of the bundled Simple Icons (lib/brandicons.js).
export function BrandIcon({ id, className = "" }) {
  const icon = BRAND_ICONS[id];
  if (!icon) return null;
  if (icon.generic) return <Sparkles role="img" aria-label={icon.title} className={className} />;
  return (
    <svg viewBox="0 0 24 24" role="img" aria-label={icon.title} className={className} style={{ color: icon.color === "currentColor" ? undefined : icon.color }}>
      <path d={icon.path} fill="currentColor" />
    </svg>
  );
}

const KIND = {
  permission: { word: "Decision", tone: "warning", Icon: Clock },
  question: { word: "Question", tone: "info", Icon: MessageCircleQuestion },
  idle: { word: "Idle", tone: "success" },
  ask: { word: "Question", tone: "info", Icon: MessageCircleQuestion },
  // The session ended while background commands ran; it does not continue by itself.
  interrupted: { word: "Interrupted", tone: "danger", Icon: Unplug },
  // Claude Code asks on its own screen before a session starts (trust this folder, …).
  dialog: { word: "Startup question", tone: "warning", Icon: MessageCircleQuestion },
};
// An idle item whose session still runs background shells is not done yet.
const BACKGROUND = { word: "Background", tone: "info", Icon: Hourglass };
// A finished turn that ends with a "Still open:" list waits for answers too.
const openPoints = (n) => ({ word: n === 1 ? "1 open point" : `${n} open points`, tone: "warning", Icon: ListChecks });
const kindOf = (kind, background, open) => (kind === "idle" && background > 0 ? BACKGROUND : kind === "idle" && open > 0 ? openPoints(open) : KIND[kind] || { word: kind, tone: "neutral" });
export function KindBadge({ kind, background, open = 0 }) {
  const k = kindOf(kind, background, open);
  return <Badge tone={k.tone}>{k.Icon && <k.Icon aria-hidden />}{k.word}</Badge>;
}
// requestWord: the word KindBadge shows for an inbox item ("Decision", "2 open points").
export const requestWord = (it) => kindOf(it.kind, it.background, it.openItems?.length || 0).word;
export const kindWord = (kind) => (KIND[kind] || { word: kind }).word;

// StateBadge: a session's state from lib/sessionstate.js; compact hides the word on narrow screens.
export function StateBadge({ st, compact = false, className = "" }) {
  return (
    <Badge tone={st.tone} className={className} title={compact ? st.word : undefined}>
      {st.Icon && <st.Icon className={st.spin ? "animate-spin" : ""} aria-hidden />}
      <span className={compact ? "max-[380px]:sr-only" : ""}>{st.word}</span>
    </Badge>
  );
}

export function WaitingBadge() {
  return <Badge tone="warning"><Hand aria-hidden />Needs you</Badge>;
}

// Toasts (dateo Toast): a short note that something worked, never an error
// (errors stay in place until they are read: ErrorLine, Banner, RegionState).
// One at a time: a new toast replaces the shown one. A passing toast leaves
// after TOAST_MS, and its time holds while the pointer is on it or focus is in
// it; it starts again at TOAST_MS when both leave. toast(text, {href, label})
// adds one action link.
//
// Live notices (an operation that runs) are kept by a key: showToast(key,
// {text, action, tone, spin}) shows or updates one in place until
// hideToast(key). Tones: "info" (default), "success".
//
// The host is a polite live region at the bottom left beside the side
// navigation; on phones above the tab bar. A page whose bottom holds its own
// controls (the conversation's composer, a side panel's buttons) gives the
// toasts a dock above them with useToastDock, so they never cover it.
export const TOAST_MS = 5000;
let push = () => {}, keep = () => {}, drop = () => {};
export function toast(text, action) { push(text, action); }
export function showToast(key, notice) { keep(key, notice); }
export function hideToast(key) { drop(key); }

const docks = [];
const dockSubs = new Set();
const dockChanged = () => { for (const fn of dockSubs) fn(); };
export function useToastDock() {
  const [el, setEl] = useState(null);
  useEffect(() => {
    if (!el) return undefined;
    docks.push(el); dockChanged();
    return () => { docks.splice(docks.indexOf(el), 1); dockChanged(); };
  }, [el]);
  return setEl;
}
const subscribeDock = (fn) => { dockSubs.add(fn); return () => dockSubs.delete(fn); };
const useDock = () => useSyncExternalStore(subscribeDock, () => docks[docks.length - 1] || null, () => null);

const TOAST_ICON = { info: Info, success: CircleCheck };

// aboveNav: the phone's tab bar is shown, so the toast sits above it.
export function Toaster({ aboveNav = false }) {
  const [entries, setEntries] = useState([]); // [{key, text, action, tone, spin, passing, seq}], the last one shows
  const seq = useRef(0);
  useEffect(() => {
    push = (text, action) => {
      const t = { key: "toast", text, action, passing: true, seq: ++seq.current };
      setEntries((xs) => [...xs.filter((x) => x.key !== "toast"), t]);
    };
    keep = (key, notice) => setEntries((xs) => (xs.some((x) => x.key === key)
      ? xs.map((x) => (x.key === key ? { ...x, ...notice } : x))
      : [...xs, { ...notice, key, seq: ++seq.current }]));
    drop = (key) => setEntries((xs) => (xs.some((x) => x.key === key) ? xs.filter((x) => x.key !== key) : xs));
    return () => { push = () => {}; keep = () => {}; drop = () => {}; };
  }, []);
  const dock = useDock();
  const shown = entries[entries.length - 1];
  const host = (
    <div id="toasts" role="status" aria-live="polite"
      className={dock
        ? "pointer-events-none absolute inset-x-0 bottom-full z-toast mb-2 flex justify-center px-3 sm:justify-start sm:px-6"
        : `pointer-events-none fixed inset-x-4 z-toast flex justify-center sm:right-auto sm:left-[calc(var(--nav-w)+1rem)] sm:bottom-4 sm:justify-start ${aboveNav ? "bottom-[calc(64px+env(safe-area-inset-bottom)+1rem)]" : "bottom-[max(1rem,env(safe-area-inset-bottom))]"}`}>
      {shown && <ToastRow key={`${shown.key}:${shown.seq}`} t={shown} onClose={() => drop(shown.key)} />}
    </div>
  );
  return dock ? createPortal(host, dock) : host;
}

function ToastRow({ t, onClose }) {
  const [hover, setHover] = useState(false);
  const [focus, setFocus] = useState(false);
  const held = hover || focus;
  useEffect(() => {
    if (!t.passing || held) return undefined;
    const timer = setTimeout(onClose, TOAST_MS);
    return () => clearTimeout(timer);
  }, [t.passing, held]); // eslint-disable-line react-hooks/exhaustive-deps
  const Icon = t.spin ? LoaderCircle : TOAST_ICON[t.tone] || (t.passing ? CircleCheck : Info);
  // A toast is inverted (fg ground): it sets --focus to the surface ink, so the
  // one focus ring (index.css) stays visible on it.
  return (
    <div data-toast onMouseEnter={() => setHover(true)} onMouseLeave={() => setHover(false)}
      onFocus={() => setFocus(true)} onBlur={(e) => { if (!e.currentTarget.contains(e.relatedTarget)) setFocus(false); }}
      onKeyDown={(e) => { if (e.key === "Escape") { e.stopPropagation(); onClose(); } }}
      className="toast-in pointer-events-auto flex w-full max-w-[420px] items-center gap-3 rounded-md bg-fg py-3 pr-3 pl-4 text-table text-surface shadow-md [--focus:var(--bg-surface)] max-sm:max-w-none">
      <Icon className={`size-4 shrink-0 ${t.spin ? "animate-spin" : ""}`} aria-hidden />
      <span className="min-w-0 flex-1">{t.text}</span>
      {t.action && <a href={t.action.href} className="shrink-0 font-semibold text-surface underline underline-offset-2 pointer-coarse:flex pointer-coarse:min-h-target-touch pointer-coarse:items-center">{t.action.label}</a>}
      <button type="button" onClick={onClose} aria-label="Dismiss" title="Dismiss"
        className="-my-1 grid size-target-min shrink-0 cursor-pointer place-items-center rounded-sm text-surface/80 hover:text-surface pointer-coarse:size-target-touch">
        <X className="size-3.5" aria-hidden />
      </button>
    </div>
  );
}

// Why: the reason a control is off, as text next to it (a tooltip cannot show
// on a disabled button, nor on a phone; Button card). The control names it
// with aria-describedby={id}.
export function Why({ id, children, className = "" }) {
  if (!children) return null;
  return <p id={id} className={`m-0 text-caption text-muted ${className}`}>{children}</p>;
}

export function ErrorLine({ children }) {
  return (
    <p role="alert" className="m-0 flex basis-full items-start gap-1.5 text-caption text-danger">
      <CircleX className="mt-px size-3.5 shrink-0" aria-hidden />{children}
    </p>
  );
}

export function EmptyState({ icon: Icon, title, children, action }) {
  return (
    <div className="flex flex-col items-center gap-2 px-6 py-8 text-center">
      {Icon && <div className="mb-2 grid size-12 place-items-center rounded-lg bg-subtle text-muted"><Icon className="size-6" aria-hidden /></div>}
      <p className="m-0 text-section">{title}</p>
      <p className="m-0 max-w-md text-table text-muted text-pretty">{children}</p>
      {action && <div className="mt-2 flex justify-center gap-2">{action}</div>}
    </div>
  );
}

// Re-render every interval so relative times stay current; returns the time of the last tick.
export function useTick(ms = 30000) {
  const [now, set] = useState(() => Date.now());
  useEffect(() => { const t = setInterval(() => set(Date.now()), ms); return () => clearInterval(t); }, [ms]);
  return now;
}
