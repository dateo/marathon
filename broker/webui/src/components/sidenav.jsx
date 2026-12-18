import { useEffect, useState } from "react";
import {
  Bot, ChartColumn, Library, Container, History, Inbox, KeyRound, LogOut, PanelLeftClose, PanelLeftOpen, Plug, Radio, Settings, SquareTerminal, Users,
} from "lucide-react";
import { SessionList } from "@/components/switcher";
import { flattenSessions, touchMru } from "@/lib/sessions";
import { chatHash, termLink } from "@/lib/format";
import { isLocalAgent } from "@/lib/agentlooks";
import { Tip } from "@/components/ui/tooltip";

// SideNav: the web UI's navigation from 640 px up, on the left. Expanded
// (sidebar-w) it shows the pages with their names and the running sessions with
// titles; collapsed (56 px) icons and one dot per session. The choice is kept
// per browser. The sessions are always there, so a conversation or a tmux
// session opens from every page: a row opens the conversation, its terminal
// icon the session's terminal window, the agent's name the agent's whole terminal.
// Team actions stay in the terminal's rail and on the Teams page, so the list
// keeps to one line per session. Under Sessions, each agent's terminal is a
// subitem: the terminal opens in the page (#/terminal/<agent>), beside this
// navigation. Below 640 px the tab bar (tabbar.jsx) takes over.

const KEY = "stack.nav.collapsed";
export function readCollapsed(win = typeof window === "undefined" ? undefined : window) {
  try {
    const v = win?.localStorage?.getItem(KEY);
    if (v === "1" || v === "0") return v === "1";
  } catch { /* storage blocked */ }
  return !!win && win.innerWidth < 1100; // narrow screens start collapsed
}
const saveCollapsed = (on) => { try { localStorage.setItem(KEY, on ? "1" : "0"); } catch { /* storage blocked */ } };

export const NAV_PAGES = [
  ["agents", "Agents", Bot], ["sessions", "Sessions", History], ["inbox", "Inbox", Inbox], ["usage", "Usage", ChartColumn],
  ["containers", "Containers", Container], ["mcp", "MCP", Plug], ["teams", "Teams", Users], ["artifacts", "Artifacts", Library], ["channels", "Channels", Radio],
];
export const ADMIN_NAV_PAGES = [["signin", "Sign-in", KeyRound]];
// Settings is everyone's (notifications on this device); its admin cards are the admins'.
const SETTINGS_PAGE = ["settings", "Settings", Settings];
export const navPages = (admin) => [...NAV_PAGES, ...(admin ? ADMIN_NAV_PAGES : []), SETTINGS_PAGE];

// CountBadge: an attention count (what waits for you), never a total
// (Mobile 3.2): danger ground, brand-ink text, a pill, at most "99+".
export function CountBadge({ n, className = "", children, ...props }) {
  return (
    <span className={`rounded-full bg-danger px-1.5 text-caption font-semibold text-brand-ink tabular-nums ${className}`} {...props}>
      {children ?? (n > 99 ? "99+" : n)}
    </span>
  );
}

// terminalAgents: the agents with a tmux (a local-model agent has none), by name.
export const terminalAgents = (activity) => (activity?.agents || []).map((a) => a.agent)
  .filter((a) => a && !isLocalAgent(a)).sort((x, y) => x.localeCompare(y, "en", { numeric: true }));

export function SideNav({ page, chat, terminal, activity, waiting, admin, connected, onSignOut }) {
  const [collapsed, setCollapsed] = useState(readCollapsed);
  const sessions = flattenSessions(activity);
  const shownInTerminal = terminal?.pane ? sessions.find((s) => s.agent === terminal.agent && s.pane === terminal.pane) : null;
  const current = chat?.agent && chat?.id ? `${chat.agent}/${chat.id}` : shownInTerminal?.key || "";
  const terminals = terminalAgents(activity);
  useEffect(() => {
    if (!current) return undefined;
    const t = setTimeout(() => touchMru(current), 2000);
    return () => clearTimeout(t);
  }, [current]);
  useEffect(() => {
    document.documentElement.dataset.nav = collapsed ? "collapsed" : "open";
    return () => { delete document.documentElement.dataset.nav; };
  }, [collapsed]);
  const toggle = () => { saveCollapsed(!collapsed); setCollapsed(!collapsed); };
  // Back from a terminal or conversation: the page you are on, or, from a
  // terminal, the page that terminal returns to.
  const back = () => {
    const h = location.hash || "#/agents";
    if (!h.startsWith("#/terminal/")) return `/${h}`;
    const b = new URLSearchParams(h.split("?")[1] || "").get("back") || "";
    return `/${b.startsWith("#/") ? b : "#/agents"}`;
  };
  const pages = navPages(admin);
  const waitingSessions = sessions.filter((s) => s.waiting).length;

  return (
    <aside aria-label="Navigation" data-collapsed={collapsed ? "true" : undefined}
      className={`sticky top-0 z-frame flex h-dvh shrink-0 flex-col border-r border-nav-line bg-nav text-nav-fg transition-[width] duration-panel max-sm:hidden pl-safe-0 pt-safe-top ${collapsed ? "w-[calc(56px+env(safe-area-inset-left))]" : "w-[calc(var(--sidebar-w)+env(safe-area-inset-left))]"}`}>
      <div className={`flex h-topbar-h shrink-0 items-center gap-1 ${collapsed ? "flex-col justify-center" : "px-3"}`}>
        {!collapsed && (
          <a href="#/" className="flex items-center rounded-md p-1" aria-label="marathon, Agents">
            <img src="/brand/marathon-wordmark-dark.svg" alt="" width="119" height="22" className="h-[22px] w-auto" />
          </a>
        )}
        <span className="flex-1" />
        <Tip label={collapsed ? "Expand the navigation" : "Collapse the navigation"} side="right">
          <button type="button" onClick={toggle} aria-expanded={!collapsed} aria-label={collapsed ? "Expand the navigation" : "Collapse the navigation"}
            className="grid size-8 place-items-center rounded-md hover:bg-nav-hover hover:text-nav-active">
            {collapsed ? <PanelLeftOpen className="size-4" aria-hidden /> : <PanelLeftClose className="size-4" aria-hidden />}
          </button>
        </Tip>
      </div>

      <nav aria-label="Pages" className={`flex shrink-0 flex-col gap-0.5 ${collapsed ? "items-center px-1" : "px-2"}`}>
        {pages.map(([p, label, Icon]) => {
          const on = page === p || (p === "sessions" && (page === "chat" || page === "terminal"));
          const count = p === "inbox" ? waiting : 0;
          const link = (
            <a key={p} href={`#/${p}`} aria-current={on ? "page" : undefined} aria-label={collapsed ? (count ? `${label}, ${count} waiting` : label) : undefined}
              className={`relative flex items-center gap-2.5 rounded-md text-label no-underline ${collapsed ? "size-10 justify-center" : "h-9 px-2.5"} ${on ? "bg-nav-hover text-nav-active shadow-[inset_var(--marker-w)_0_0_var(--brand)]" : "text-nav-fg hover:bg-nav-hover hover:text-nav-active"}`}>
              <Icon className="size-4 shrink-0" aria-hidden />
              {!collapsed && <span className="flex-1">{label}</span>}
              {count > 0 && (collapsed
                ? <CountBadge n={count} className="absolute top-1 right-1 px-1" aria-hidden />
                : <CountBadge n={count} />)}
            </a>
          );
          if (collapsed) return <Tip key={p} label={label} side="right">{link}</Tip>;
          if (p !== "sessions" || terminals.length === 0) return link;
          return (
            <div key={p} className="flex flex-col gap-0.5">
              {link}
              <ul aria-label="Terminals" className="m-0 ml-[18px] flex list-none flex-col gap-0.5 border-l border-nav-line p-0 pl-2">
                {terminals.map((a) => {
                  const here = page === "terminal" && terminal?.agent === a;
                  return (
                    <li key={a}>
                      <a href={termLink(a, "", back().replace(/^\//, ""))} aria-current={here ? "page" : undefined}
                        className={`flex h-8 items-center gap-2 rounded-md px-2 text-caption no-underline ${here ? "bg-nav-hover text-nav-active" : "text-nav-fg hover:bg-nav-hover hover:text-nav-active"}`}>
                        <SquareTerminal className="size-3.5 shrink-0" aria-hidden />
                        <span className="min-w-0 flex-1 truncate" translate="no">{a}</span>
                        <span className="text-nav-section">Terminal</span>
                      </a>
                    </li>
                  );
                })}
              </ul>
            </div>
          );
        })}
      </nav>

      <section aria-labelledby={collapsed ? undefined : "nav-running"} aria-label={collapsed ? "Running sessions" : undefined} className={`mt-3 flex min-h-0 flex-1 flex-col gap-2 border-t border-nav-line pt-3 ${collapsed ? "items-center" : "px-2"}`}>
        {!collapsed && (
          // Not a heading: the navigation comes before the page's h1.
          <p className="m-0 flex items-baseline gap-2 px-1 text-caption font-medium text-nav-section">
            <span id="nav-running" className="whitespace-nowrap">Running sessions</span>
            <span className="ml-auto font-normal"><span className="sr-only">Find a session: </span><kbd className="font-mono">Alt+K</kbd></span>
            {waitingSessions > 0 && <CountBadge n={waitingSessions} className="whitespace-nowrap">{waitingSessions} waiting</CountBadge>}
          </p>
        )}
        <div className={`flex min-h-0 flex-1 flex-col gap-2 overflow-y-auto pb-2 [scrollbar-width:thin] ${collapsed ? "items-center" : ""}`}>
          {sessions.length === 0 && !collapsed && <p className="m-0 px-1 text-caption text-nav-section">No session runs.</p>}
          <SessionList sessions={sessions} current={current} expanded={!collapsed}
            onPick={(s) => { location.hash = chatHash(s.agent, s.sessionId, location.hash); }}
            onAgent={(a) => { location.href = isLocalAgent(a) ? "#/agents" : termLink(a, "", back()); }}
            termHref={(s) => (s.pane && !isLocalAgent(s.agent) ? termLink(s.agent, s.pane, back()) : "")} />
        </div>
      </section>

      <div className={`flex shrink-0 items-center gap-2 border-t border-nav-line py-2 ${collapsed ? "flex-col" : "px-3"}`}>
        <span className="flex items-center gap-1.5 text-caption">
          <i className={`size-2 rounded-full ${connected ? "bg-success" : "bg-danger"}`} aria-hidden />
          {collapsed ? <span className="sr-only">{connected ? "Connected" : "Not connected"}</span> : (connected ? "Connected" : "Not connected")}
        </span>
        <span className="flex-1" />
        {collapsed
          ? <Tip label="Sign out" side="right"><button type="button" onClick={onSignOut} aria-label="Sign out" className="flex size-8 items-center justify-center rounded-md text-caption hover:bg-nav-hover hover:text-nav-active"><LogOut className="size-4" aria-hidden /></button></Tip>
          : <button type="button" onClick={onSignOut} className="flex items-center gap-1.5 rounded-md px-2 py-1 text-caption hover:bg-nav-hover hover:text-nav-active"><LogOut className="size-4" aria-hidden />Sign out</button>}
      </div>
    </aside>
  );
}
