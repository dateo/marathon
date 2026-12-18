import { useEffect, useState } from "react";
import { Bot, History, Inbox, LogOut, Menu, SquareTerminal, X } from "lucide-react";
import { Dialog } from "@/components/ui/dialog";
import { ADMIN_NAV_PAGES, CountBadge, NAV_PAGES, terminalAgents } from "@/components/sidenav";
import { flattenSessions } from "@/lib/sessions";
import { agentNumber, chatHash, termLink } from "@/lib/format";
import { isLocalAgent } from "@/lib/agentlooks";

// TabBar: the phone's navigation (Mobile 3.2), at the bottom where the thumb
// reaches. The three pages used most are tabs; More opens the menu sheet, the
// side navigation's complete map. Shown below 640 px, where the top bar has no
// room for every page; hidden on the conversation, which has its own back
// button and a composer at the bottom.
const TABS = ["agents", "inbox", "sessions"];

export function TabBar({ page, waiting, admin, connected, onSignOut, activity }) {
  const [more, setMore] = useState(false);
  useEffect(() => { setMore(false); }, [page]);
  const inMore = !TABS.includes(page);
  // Active: nav-fg-active and a marker-w brand bar on the top edge.
  const on = "text-nav-active shadow-[inset_0_var(--marker-w)_0_var(--brand)]";
  const tab = (href, here, Icon, label, badge) => (
    <a href={href} aria-current={here ? "page" : undefined}
      className={`relative flex min-h-bottomnav-h min-w-target-touch flex-1 flex-col items-center justify-center gap-0.5 text-caption no-underline ${here ? on : "text-nav-fg"}`}>
      <Icon className="size-5" aria-hidden />
      {label}
      {badge > 0 && <CountBadge n={badge} className="absolute top-1 left-1/2 ml-2" aria-label={`${badge} waiting`} />}
    </a>
  );
  return (
    <>
      <nav aria-label="Pages" className="fixed inset-x-0 bottom-0 z-frame flex border-t border-nav-line bg-nav px-safe-0 pb-[env(safe-area-inset-bottom)] sm:hidden">
        {tab("#/agents", page === "agents", Bot, "Agents")}
        {tab("#/inbox", page === "inbox", Inbox, "Inbox", waiting)}
        {tab("#/sessions", page === "sessions", History, "Sessions")}
        <button type="button" onClick={() => setMore(true)} aria-haspopup="dialog" aria-current={inMore ? "page" : undefined}
          className={`flex min-h-bottomnav-h min-w-target-touch flex-1 flex-col items-center justify-center gap-0.5 text-caption ${inMore ? on : "text-nav-fg"}`}>
          <Menu className="size-5" aria-hidden />More
        </button>
      </nav>
      <Dialog open={more} onClose={() => setMore(false)} variant="sheet" aria-labelledby="more-title" className="border-nav-line bg-nav text-nav-fg">
        <MoreSheet page={page} waiting={waiting} admin={admin} connected={connected} activity={activity}
          onClose={() => setMore(false)} onSignOut={onSignOut} />
      </Dialog>
    </>
  );
}

// MoreSheet: the side navigation as a bottom sheet (Mobile 3.2, AppShell menu
// sheet) on nav-bg: the same pages in the same order with their icons (the
// tab bar's too, so it is the complete map), the agents' terminals under Sessions,
// the running sessions, then the connection and Sign out. Rows row-h-touch.
// Esc, the scrim, Close, Back and a chosen entry close it.
function MoreSheet({ page, waiting, admin, connected, activity, onClose, onSignOut }) {
  const pages = admin ? [...NAV_PAGES, ...ADMIN_NAV_PAGES] : NAV_PAGES;
  const terminals = terminalAgents(activity);
  const back = `/${location.hash || "#/agents"}`;
  const row = "flex min-h-row-h-touch items-center gap-3 rounded-md px-3 text-body no-underline";
  const idle = "text-nav-fg hover:bg-nav-hover hover:text-nav-active";
  return (
    <div className="flex max-h-[90dvh] flex-col">
      {/* The sheet's title, as a dialog's is (h2); its sections are h3. */}
      <h2 id="more-title" className="sr-only">More pages</h2>
      <div className="flex shrink-0 items-center justify-between border-b border-nav-line pr-safe-2 pl-safe-4">
        <span className="flex items-center gap-1.5 text-caption">
          <i className={`size-2 rounded-full ${connected ? "bg-success" : "bg-danger"}`} aria-hidden />{connected ? "Connected" : "Not connected"}
        </span>
        <button type="button" onClick={onClose} aria-label="Close" className="grid size-target-touch place-items-center rounded-md text-nav-fg hover:bg-nav-hover hover:text-nav-active">
          <X className="size-5" aria-hidden />
        </button>
      </div>
      <div className="flex min-h-0 flex-col gap-2 overflow-y-auto overscroll-contain px-safe-2 py-2">
        <nav aria-label="All pages">
          <ul className="m-0 flex list-none flex-col gap-0.5 p-0">
            {pages.map(([p, label, Icon]) => (
              <li key={p}>
                <a href={`#/${p}`} aria-current={p === page ? "page" : undefined}
                  className={`${row} ${p === page ? "bg-nav-hover text-nav-active shadow-[inset_var(--marker-w)_0_0_var(--brand)]" : idle}`}>
                  <Icon className="size-5 shrink-0" aria-hidden />
                  <span className="flex-1">{label}</span>
                  {p === "inbox" && waiting > 0 && <CountBadge n={waiting} aria-label={`${waiting} waiting`} />}
                </a>
                {p === "sessions" && terminals.length > 0 && (
                  <ul aria-label="Terminals" className="m-0 ml-5 flex list-none flex-col gap-0.5 border-l border-nav-line p-0 pl-2">
                    {terminals.map((a) => (
                      <li key={a}>
                        <a href={termLink(a, "", back)} className={`${row} ${idle}`}>
                          <SquareTerminal className="size-4 shrink-0" aria-hidden />
                          <span className="min-w-0 flex-1 truncate" translate="no">{a}</span>
                          <span className="text-caption text-nav-section">Terminal</span>
                        </a>
                      </li>
                    ))}
                  </ul>
                )}
              </li>
            ))}
          </ul>
        </nav>
        <RunningSessions activity={activity} back={back} row={row} idle={idle} />
      </div>
      <div className="shrink-0 border-t border-nav-line px-safe-2 pt-1 pb-safe-1">
        <button type="button" onClick={onSignOut} className={`${row} w-full ${idle}`}>
          <LogOut className="size-5 shrink-0" aria-hidden />Sign out
        </button>
      </div>
    </div>
  );
}

// RunningSessions: the sheet's list of running sessions, so a conversation or
// its tmux window opens from every page on the phone too.
function RunningSessions({ activity, back, row, idle }) {
  const sessions = flattenSessions(activity);
  if (!sessions.length) return null;
  return (
    <section aria-labelledby="more-sessions" className="border-t border-nav-line pt-2">
      <h3 id="more-sessions" className="m-0 px-3 py-1 text-caption font-medium text-nav-section">Running sessions</h3>
      <ul className="m-0 flex list-none flex-col gap-0.5 p-0">
        {sessions.map((s) => (
          <li key={s.key} className="flex items-center gap-1">
            <a href={chatHash(s.agent, s.sessionId, location.hash)} className={`${row} min-w-0 flex-1 ${idle}`}>
              <i className="size-2.5 shrink-0 rounded-[2px]" style={{ background: `var(--chart-${agentNumber(s.agent)})` }} aria-hidden />
              <span className="min-w-0 flex-1 truncate">{s.title}</span>
              {s.waiting && <span className="text-caption text-warning">waiting</span>}
            </a>
            {s.pane && !isLocalAgent(s.agent) && (
              <a href={termLink(s.agent, s.pane, back)} aria-label={`${s.title} in the terminal`} className={`grid size-row-h-touch shrink-0 place-items-center rounded-md ${idle}`}>
                <SquareTerminal className="size-5" aria-hidden />
              </a>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}
