import { useEffect, useState } from "react";
import {
  Bot, ChartColumn, Library, Container, History, Inbox, KeyRound, LogOut, PanelLeftClose, PanelLeftOpen, Plug, Radio, Settings, Users,
} from "lucide-react";
import { SessionList } from "@/components/switcher";
import { flattenSessions, touchMru } from "@/lib/sessions";
import { chatHash, termLink } from "@/lib/format";
import { isLocalAgent } from "@/lib/agentlooks";

// SideNav: the web UI's navigation from 640 px up, on the left. Expanded
// (240 px) it shows the pages with their names and the running sessions with
// titles; collapsed (56 px) icons and one dot per session. The choice is kept
// per browser. The sessions are always there, so a conversation or a tmux
// session opens from every page: a row opens the conversation, its terminal
// icon the session's tmux window, the agent's name the agent's whole tmux.
// Team actions stay in the terminal's rail and on the Teams page, so the list
// keeps to one line per session. Below 640 px the tab bar (tabbar.jsx) takes over.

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
export const ADMIN_NAV_PAGES = [["signin", "Sign-in", KeyRound], ["settings", "Settings", Settings]];

export function SideNav({ page, chat, activity, waiting, admin, connected, onSignOut }) {
  const [collapsed, setCollapsed] = useState(readCollapsed);
  const sessions = flattenSessions(activity);
  const current = chat?.agent && chat?.id ? `${chat.agent}/${chat.id}` : "";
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
  const back = () => `/${location.hash || "#/agents"}`;
  const pages = admin ? [...NAV_PAGES, ...ADMIN_NAV_PAGES] : NAV_PAGES;
  const waitingSessions = sessions.filter((s) => s.waiting).length;

  return (
    <aside aria-label="Navigation" data-collapsed={collapsed ? "true" : undefined}
      className={`sticky top-0 z-30 flex h-dvh shrink-0 flex-col border-r border-white/10 bg-nav text-nav-fg transition-[width] duration-150 max-sm:hidden ${collapsed ? "w-[56px]" : "w-[240px]"}`}>
      <div className={`flex h-[52px] shrink-0 items-center gap-1 ${collapsed ? "flex-col justify-center" : "px-3"}`}>
        {!collapsed && (
          <a href="#/" className="flex items-center rounded-md p-1 focus-visible:outline-2 focus-visible:outline-brand" aria-label="marathon, Agents" title="marathon">
            <img src="/brand/marathon-wordmark-dark.svg" alt="" width="119" height="22" className="h-[22px] w-auto" />
          </a>
        )}
        <span className="flex-1" />
        <button type="button" onClick={toggle} aria-expanded={!collapsed} aria-label={collapsed ? "Expand the navigation" : "Collapse the navigation"}
          title={collapsed ? "Expand" : "Collapse"} className="grid size-8 place-items-center rounded-md hover:bg-nav-hover hover:text-nav-active">
          {collapsed ? <PanelLeftOpen className="size-4" aria-hidden /> : <PanelLeftClose className="size-4" aria-hidden />}
        </button>
      </div>

      <nav aria-label="Pages" className={`flex shrink-0 flex-col gap-0.5 ${collapsed ? "items-center px-1" : "px-2"}`}>
        {pages.map(([p, label, Icon]) => {
          const on = page === p || (p === "sessions" && page === "chat");
          const count = p === "inbox" ? waiting : 0;
          return (
            <a key={p} href={`#/${p}`} aria-current={on ? "page" : undefined} aria-label={collapsed ? (count ? `${label}, ${count} waiting` : label) : undefined}
              title={collapsed ? label : undefined}
              className={`relative flex items-center gap-2.5 rounded-md text-label no-underline ${collapsed ? "size-10 justify-center" : "h-9 px-2.5"} ${on ? "bg-nav-hover text-nav-active shadow-[inset_2px_0_0_var(--brand)]" : "text-nav-fg hover:bg-nav-hover hover:text-nav-active"}`}>
              <Icon className="size-4 shrink-0" aria-hidden />
              {!collapsed && <span className="flex-1">{label}</span>}
              {count > 0 && (collapsed
                ? <span className="absolute top-1 right-1 rounded-full bg-warning px-1 text-[10px] font-semibold leading-3.5 text-surface" aria-hidden>{count}</span>
                : <span className="rounded-full bg-warning px-1.5 text-caption font-semibold text-surface">{count}</span>)}
            </a>
          );
        })}
      </nav>

      <section aria-label="Running sessions" className={`mt-3 flex min-h-0 flex-1 flex-col gap-2 border-t border-white/10 pt-3 ${collapsed ? "items-center" : "px-2"}`}>
        {!collapsed && (
          <h2 className="m-0 flex items-baseline gap-2 px-1 text-caption font-medium text-faint" title="Alt+K finds a session">
            <span className="whitespace-nowrap">Running sessions</span>
            {waitingSessions > 0 && <span className="ml-auto whitespace-nowrap text-warning">{waitingSessions} waiting</span>}
          </h2>
        )}
        <div className={`flex min-h-0 flex-1 flex-col gap-2 overflow-y-auto pb-2 [scrollbar-width:thin] ${collapsed ? "items-center" : ""}`}>
          {sessions.length === 0 && !collapsed && <p className="m-0 px-1 text-caption text-faint">No session runs.</p>}
          <SessionList sessions={sessions} current={current} expanded={!collapsed}
            onPick={(s) => { location.hash = chatHash(s.agent, s.sessionId, location.hash); }}
            onAgent={(a) => { location.href = isLocalAgent(a) ? "#/agents" : termLink(a, "", back()); }}
            termHref={(s) => (s.pane && !isLocalAgent(s.agent) ? termLink(s.agent, s.pane, back()) : "")} />
        </div>
      </section>

      <div className={`flex shrink-0 items-center gap-2 border-t border-white/10 py-2 ${collapsed ? "flex-col" : "px-3"}`}>
        <span className="flex items-center gap-1.5 text-caption" title={connected ? "Connected" : "Not connected"}>
          <i className={`size-2 rounded-full ${connected ? "bg-success" : "bg-danger"}`} aria-hidden />
          {collapsed ? <span className="sr-only">{connected ? "Connected" : "Not connected"}</span> : (connected ? "Connected" : "Not connected")}
        </span>
        <span className="flex-1" />
        <button type="button" onClick={onSignOut} aria-label="Sign out" title="Sign out"
          className={`flex items-center gap-1.5 rounded-md text-caption hover:bg-nav-hover hover:text-nav-active ${collapsed ? "size-8 justify-center" : "px-2 py-1"}`}>
          <LogOut className="size-4" aria-hidden />{!collapsed && "Sign out"}
        </button>
      </div>
    </aside>
  );
}
