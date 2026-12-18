import { useEffect, useRef, useState } from "react";
import { Clock, Hand, Sparkles, Hourglass, ListChecks, LoaderCircle, MessageCircleQuestion, CircleX, CircleCheck, Unplug, X } from "lucide-react";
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
export function KindBadge({ kind, background, open = 0 }) {
  const k = kind === "idle" && background > 0 ? BACKGROUND : kind === "idle" && open > 0 ? openPoints(open) : KIND[kind] || { word: kind, tone: "neutral" };
  return <Badge tone={k.tone}>{k.Icon && <k.Icon aria-hidden />}{k.word}</Badge>;
}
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

// Toasts (dateo Toast): bottom right, fg ground with surface text, 5 s. An
// action ({href, label}) adds a link and keeps the toast for 10 s. Every
// toast has a close button; closing a live notice hides it until it is shown
// anew (showToast with the same key).
//
// Live notices (an operation that runs, the broker not answering) are toasts
// too, kept by a key: showToast(key, {text, action, tone, spin}) shows or
// updates one until hideToast(key), or for `ms` when given. Tones: "info"
// (default), "success", "danger". They sit above the passing toasts.
let push = () => {}, keep = () => {}, drop = () => {};
export function toast(text, action) { push(text, action); }
export function showToast(key, notice) { keep(key, notice); }
export function hideToast(key) { drop(key); }

const TOAST_ICON = { info: CircleCheck, success: CircleCheck, danger: CircleX };

export function Toaster() {
  const [items, setItems] = useState([]);
  const [kept, setKept] = useState({});
  const seq = useRef(0);
  const timers = useRef({});
  useEffect(() => {
    push = (text, action) => {
      const id = ++seq.current;
      setItems((xs) => [...xs.slice(-3), { id, text, action }]);
      timers.current[`t${id}`] = setTimeout(() => setItems((xs) => xs.filter((x) => x.id !== id)), action ? 10000 : 5000);
    };
    drop = (key) => {
      clearTimeout(timers.current[key]);
      setKept((k) => { if (!(key in k)) return k; const n = { ...k }; delete n[key]; return n; });
    };
    keep = (key, notice) => {
      clearTimeout(timers.current[key]);
      setKept((k) => ({ ...k, [key]: notice }));
      if (notice.ms) timers.current[key] = setTimeout(() => drop(key), notice.ms);
    };
    return () => { push = () => {}; keep = () => {}; drop = () => {}; };
  }, []);
  const close = (id) => { clearTimeout(timers.current[`t${id}`]); setItems((xs) => xs.filter((x) => x.id !== id)); };
  // A toast is inverted (fg ground): it sets --focus to the surface ink, so the
  // one focus ring (index.css) stays visible on it.
  const iconButton = "touch-hit grid size-6 shrink-0 place-items-center rounded-sm text-surface/80 hover:text-surface";
  const row = (key, t, passing) => {
    const Icon = t.spin ? LoaderCircle : TOAST_ICON[t.tone || "info"];
    return (
      <div key={key} role={t.tone === "danger" ? "alert" : "status"}
        className={`flex items-center gap-2 rounded-md px-4 py-2.5 text-table shadow-md [--focus:var(--bg-surface)] ${t.tone === "danger" ? "bg-danger text-surface" : "bg-fg text-surface"}`}>
        <Icon className={`size-4 shrink-0 ${t.spin ? "animate-spin" : ""}`} aria-hidden />
        <span className="min-w-0">{t.text}</span>
        {t.action && <a href={t.action.href} className="shrink-0 font-semibold text-surface underline underline-offset-2">{t.action.label}</a>}
        <button type="button" onClick={() => (passing ? close(key) : drop(key))} aria-label="Close" title="Close" className={`-mr-2 ${iconButton}`}><X className="size-3.5" aria-hidden /></button>
      </div>
    );
  };
  return (
    <div id="toasts" aria-live="polite" className="fixed right-4 bottom-4 z-toast flex max-w-[calc(100%-2rem)] flex-col items-end gap-2 max-sm:bottom-[calc(72px+env(safe-area-inset-bottom))] sm:max-w-[min(560px,calc(100%-var(--nav-w)-2rem))]">
      {Object.entries(kept).map(([key, t]) => row(key, t, false))}
      {items.map((t) => row(t.id, t, true))}
    </div>
  );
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
      <h4 className="m-0 text-section">{title}</h4>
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
