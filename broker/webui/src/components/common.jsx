import { useEffect, useRef, useState } from "react";
import { Clock, Hand, Hourglass, ListChecks, MessageCircleQuestion, CircleX, CircleCheck, Unplug } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { agentNumber } from "@/lib/format";

export function AgentChip({ agent, className = "" }) {
  return (
    <span className={`inline-flex items-center gap-1.5 whitespace-nowrap ${className}`} translate="no">
      <i className="size-2.5 shrink-0 rounded-[2px]" style={{ background: `var(--chart-${agentNumber(agent)})` }} />
      <span className="text-fg">{agent}</span>
    </span>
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

export function WaitingBadge() {
  return <Badge tone="warning"><Hand aria-hidden />Needs you</Badge>;
}

// Toasts (dateo Toast): bottom left, fg ground with surface text, 5 s, held on hover.
let push = () => {};
export function toast(text) { push(text); }
export function Toaster() {
  const [items, setItems] = useState([]);
  const seq = useRef(0);
  useEffect(() => {
    push = (text) => {
      const id = ++seq.current;
      setItems((xs) => [...xs, { id, text }]);
      setTimeout(() => setItems((xs) => xs.filter((x) => x.id !== id)), 5000);
    };
  }, []);
  return (
    <div aria-live="polite" className="fixed bottom-4 left-4 z-50 max-sm:bottom-[calc(72px+env(safe-area-inset-bottom))] flex max-w-[calc(100%-2rem)] flex-col gap-2">
      {items.map((t) => (
        <div key={t.id} role="status" className="flex items-center gap-2 rounded-md bg-fg px-4 py-2.5 text-table text-surface shadow-md">
          <CircleCheck className="size-4 shrink-0" aria-hidden />{t.text}
        </div>
      ))}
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
