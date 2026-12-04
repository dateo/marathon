import { useEffect, useRef, useState } from "react";
import { Bot, History, Inbox, LogOut, Menu, SquareTerminal, X } from "lucide-react";
import { flattenSessions } from "@/lib/sessions";
import { agentNumber, chatHash, termLink } from "@/lib/format";
import { isLocalAgent } from "@/lib/agentlooks";

// TabBar: the phone's navigation, at the bottom where the thumb reaches. The
// three pages used most are tabs; More opens the others in a sheet. Shown
// below 640 px, where the top bar has no room for every page; hidden on the
// conversation, which has its own back button and a composer at the bottom.
export const MORE_PAGES = [
  ["usage", "Usage"], ["containers", "Containers"], ["mcp", "MCP"], ["teams", "Teams"], ["artifacts", "Artifacts"], ["channels", "Channels"],
];
const ADMIN_PAGES = [["signin", "Sign-in"], ["settings", "Settings"]];

export function TabBar({ page, waiting, admin, connected, onSignOut, activity }) {
  const [more, setMore] = useState(false);
  const sheet = useRef(null);
  useEffect(() => { setMore(false); }, [page]);
  useEffect(() => {
    const d = sheet.current;
    if (d && more && !d.open) d.showModal?.();
    if (d && !more && d.open) d.close?.();
  }, [more]);
  const pages = admin ? [...MORE_PAGES, ...ADMIN_PAGES] : MORE_PAGES;
  const inMore = pages.some(([p]) => p === page);
  const tab = (href, on, Icon, label, badge) => (
    <a href={href} aria-current={on ? "page" : undefined}
      className={`relative flex min-h-14 flex-1 flex-col items-center justify-center gap-0.5 text-caption no-underline ${on ? "text-nav-active" : "text-nav-fg"}`}>
      <Icon className="size-5" aria-hidden />
      {label}
      {badge > 0 && <span className="absolute top-1.5 left-1/2 ml-2 rounded-full bg-warning px-1.5 text-[11px] font-semibold leading-4 text-surface" aria-label={`${badge} waiting`}>{badge}</span>}
    </a>
  );
  return (
    <>
      <nav aria-label="Pages" className="fixed inset-x-0 bottom-0 z-30 flex border-t border-white/10 bg-nav pb-[env(safe-area-inset-bottom)] sm:hidden">
        {tab("#/agents", page === "agents", Bot, "Agents")}
        {tab("#/inbox", page === "inbox", Inbox, "Inbox", waiting)}
        {tab("#/sessions", page === "sessions", History, "Sessions")}
        <button type="button" onClick={() => setMore(true)} aria-haspopup="dialog" aria-current={inMore ? "page" : undefined}
          className={`flex min-h-14 flex-1 flex-col items-center justify-center gap-0.5 text-caption ${inMore ? "text-nav-active" : "text-nav-fg"}`}>
          <Menu className="size-5" aria-hidden />More
        </button>
      </nav>
      <dialog ref={sheet} aria-label="More pages" onCancel={(e) => { e.preventDefault(); setMore(false); }}
        onClick={(e) => { if (e.target === sheet.current) setMore(false); }}
        className="mx-0 mt-auto mb-0 w-full max-w-none rounded-t-lg border-0 bg-surface p-0 text-fg shadow-lg backdrop:bg-[color-mix(in_srgb,var(--nav-bg)_60%,transparent)]">
        <div className="flex items-center justify-between border-b border-line px-4 py-2">
          <span className="flex items-center gap-1.5 text-caption text-muted">
            <i className={`size-2 rounded-full ${connected ? "bg-success" : "bg-danger"}`} aria-hidden />{connected ? "Connected" : "Not connected"}
          </span>
          <button type="button" onClick={() => setMore(false)} aria-label="Close" className="grid size-11 place-items-center rounded-md text-muted"><X className="size-5" aria-hidden /></button>
        </div>
        <ul className="m-0 grid list-none grid-cols-2 gap-1 p-2 pb-[calc(8px+env(safe-area-inset-bottom))]">
          {pages.map(([p, label]) => (
            <li key={p}>
              <a href={`#/${p}`} aria-current={p === page ? "page" : undefined}
                className={`flex min-h-12 items-center rounded-md px-3 text-body no-underline ${p === page ? "bg-brand-soft text-brand" : "text-fg hover:bg-hover"}`}>{label}</a>
            </li>
          ))}
          <RunningSessions activity={activity} />
          <li className="col-span-2">
            <button type="button" onClick={onSignOut} className="flex min-h-12 w-full items-center gap-2 rounded-md px-3 text-body text-danger hover:bg-hover">
              <LogOut className="size-4" aria-hidden />Sign out
            </button>
          </li>
        </ul>
      </dialog>
    </>
  );
}

// RunningSessions: the sheet's list of running sessions, so a conversation or
// its tmux window opens from every page on the phone too.
function RunningSessions({ activity }) {
  const sessions = flattenSessions(activity);
  if (!sessions.length) return null;
  const back = `/${location.hash || "#/agents"}`;
  return (
    <li className="col-span-2 border-t border-line pt-2">
      <h2 className="m-0 px-3 pb-1 text-caption font-medium uppercase tracking-wide text-muted">Running sessions</h2>
      <ul className="m-0 flex max-h-[40vh] list-none flex-col gap-0.5 overflow-y-auto p-0">
        {sessions.map((s) => (
          <li key={s.key} className="flex items-center gap-1">
            <a href={chatHash(s.agent, s.sessionId, location.hash)} className="flex min-h-12 min-w-0 flex-1 items-center gap-2 rounded-md px-3 text-body text-fg no-underline hover:bg-hover">
              <i className="size-2.5 shrink-0 rounded-[2px]" style={{ background: `var(--chart-${agentNumber(s.agent)})` }} aria-hidden />
              <span className="min-w-0 flex-1 truncate">{s.title}</span>
              {s.waiting && <span className="text-caption text-warning">waiting</span>}
            </a>
            {s.pane && !isLocalAgent(s.agent) && (
              <a href={termLink(s.agent, s.pane, back)} aria-label={`${s.title} in the terminal`} className="grid size-12 shrink-0 place-items-center rounded-md text-muted hover:bg-hover">
                <SquareTerminal className="size-5" aria-hidden />
              </a>
            )}
          </li>
        ))}
      </ul>
    </li>
  );
}
