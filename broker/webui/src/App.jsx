import { useCallback, useEffect, useRef, useState } from "react";
import { Search } from "lucide-react";
import { Toaster, requestWord, toast } from "@/components/common";
import { BrokerBanner } from "@/components/brokerbanner";
import { onRetry, setConnected as storeConnected } from "@/lib/connection";
import { AgentsPage } from "@/pages/Agents";
import { InboxPage } from "@/pages/Inbox";
import { ItemPanel, NewSessionPanel } from "@/pages/Panels";
import { LoginPage } from "@/pages/Login";
import { UsagePage } from "@/pages/Usage";
import { ContainersPage } from "@/pages/Containers";
import { MCPPage } from "@/pages/MCP";
import { SignInSettingsPage } from "@/pages/SignInSettings";
import { AdminOnly, SettingsPage } from "@/pages/Settings";
import { ChannelsPage } from "@/pages/Channels";
import { ArtifactsPage } from "@/pages/Artifacts";
import { TeamsPage } from "@/pages/Teams";
import { TabBar } from "@/components/tabbar";
import { HostJobBar } from "@/components/hostjob";
import { eventsLive, useEvent } from "@/lib/events";
import { AppSwitcher, ChatRail } from "@/components/appswitcher";
import { SideNav } from "@/components/sidenav";
import { SessionsPage } from "@/pages/Sessions";
import { ChatPage } from "@/pages/Chat";
import { chatHash, termLink } from "@/lib/format";
import { TerminalFrame } from "@/components/terminalframe";
import { FIND_SESSION } from "@/components/switcher";
import { PHONE, isPhone, leaveTo, replaceHash, trackHistory, useMedia } from "@/lib/history";

// openChatWhenReady: a session just started on a local-model agent opens as a
// conversation once its relay reports the session's id (it has no terminal).
export async function openChatWhenReady({ agent, pane }, from, tries = 30, wait = sleep) {
  for (let i = 0; i < tries; i++) {
    try {
      const d = await api("/api/activity");
      const s = d?.agents?.find((a) => a.agent === agent)?.sessions?.find((x) => x.pane === pane && x.sessionId);
      if (s) { location.hash = chatHash(agent, s.sessionId, from); return true; }
    } catch { /* try again */ }
    await wait(1000);
  }
  toast(`The session on ${agent} started; open it from the Agents page when it shows.`);
  return false;
}

// openStarted: where a session started from the New session panel opens. On a
// phone its conversation (Mobile 1: phones work in conversations, not in the
// terminal, CR-marathon-09), and so for a local-model agent, which has no
// terminal; on a desktop straight to its terminal window (not tmux's active
// one), in place of the panel.
export function openStarted(started, from, wait) {
  if (!started?.pane) return undefined;
  if (isLocalAgent(started.agent) || isPhone()) return openChatWhenReady(started, from, undefined, wait);
  replaceHash(termLink(started.agent, started.pane, from));
  return undefined;
}
import { agentName, isLocalAgent, setAgentLooks } from "@/lib/agentlooks";
import { api, signIn, sleep, SignedOut } from "@/lib/api";
import { disablePush, pushState } from "@/lib/webpush";

// BROKER_GRACE: how long the broker may fail to answer before the page says so.
const BROKER_GRACE = 10000;
const timeoutSignal = (ms) => (typeof AbortSignal.timeout === "function" ? AbortSignal.timeout(ms) : undefined);

// Routes live in the URL (Interface rules): #/agents, #/agents/new?agent=…, #/teams/new?agent=…&team=…,
// #/inbox, #/inbox/r/<id>, #/inbox/new, #/usage?range=7d&metric=cost,
// #/containers, #/containers/job/<id>, #/signin, #/settings, #/sessions?q=&agent=&live=1&sort=usage,
// #/sessions/s/<agent>/<id>, #/chat/<agent>/<session id>?from=<page>, #/terminal/<agent>?pane=%3&back=….
export function parseRoute(hash) {
  const [path, query = ""] = hash.replace(/^#/, "").split("?");
  const parts = path.split("/").filter(Boolean);
  const page = ["inbox", "usage", "containers", "mcp", "signin", "settings", "channels", "teams", "sessions", "chat", "terminal", "artifacts"].includes(parts[0]) ? parts[0] : "agents";
  const q = new URLSearchParams(query);
  let panel = null;
  if (parts[1] === "r" && parts[2]) panel = { type: "item", id: parts[2] };
  if (parts[1] === "new") panel = { type: "new", agent: q.get("agent") || "", team: q.get("team") || "" };
  if (parts[1] === "job" && parts[2]) panel = { type: "job", id: parts[2] };
  if (parts[1] === "s" && parts[2] && parts[3]) panel = { type: "session", agent: parts[2], id: parts[3] };
  if (page === "artifacts") return { page, panel: null, query: q, slug: decodeURIComponent(parts[1] || "") };
  if (page === "terminal") {
    const back = q.get("back") || "";
    return { page, panel: null, query: q, terminal: { agent: decodeURIComponent(parts[1] || ""), pane: q.get("pane") || "", back: back.startsWith("#/") ? back : "#/agents", mode: q.get("mode") === "login" ? "login" : "" } };
  }
  if (page === "chat") {
    const from = q.get("from") || "";
    return { page, panel: null, query: q, chat: { agent: parts[1] || "", id: parts[2] || "", from: from.startsWith("#/") && !from.startsWith("#/chat/") ? from : "" } };
  }
  return { page, panel, query: q, range: q.get("range") || "", metric: q.get("metric") || "" };
}

// The page names, for the window's title and the phone's top bar.
export const PAGE_TITLES = { agents: "Agents", inbox: "Inbox", usage: "Usage", containers: "Containers", mcp: "MCP servers", signin: "Sign-in", settings: "Settings", channels: "Channels", artifacts: "Artifacts", teams: "Teams", sessions: "Sessions", chat: "Conversation", terminal: "Terminal" };

// theme-color (Mobile 6, CR-marathon-19): the browser's and the phone's bars
// take the colour of what lies under them: below 640px the top bar on
// nav-bg, wider the page on bg-page; per theme, from the tokens.
export function paintThemeColor(root = document.documentElement) {
  const css = getComputedStyle(root);
  for (const meta of document.querySelectorAll('meta[name="theme-color"][data-ground]')) {
    const v = css.getPropertyValue(meta.dataset.ground === "nav" ? "--nav-bg" : "--bg-page").trim();
    if (v) meta.setAttribute("content", v);
  }
}

function useTheme() {
  const [theme, setTheme] = useState(() => (matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light"));
  useEffect(() => {
    const mq = matchMedia("(prefers-color-scheme: dark)");
    const on = () => setTheme(mq.matches ? "dark" : "light");
    mq.addEventListener("change", on);
    return () => mq.removeEventListener("change", on);
  }, []);
  useEffect(() => {
    document.documentElement.dataset.theme = theme;
    paintThemeColor();
  }, [theme]);
  return theme;
}

// usePushRenewal: once signed in, renew this browser's notification
// subscription with the broker (lib/webpush.js, as Settings does), which keeps
// it only while it is renewed, for the user signed in. Never asks for the
// permission.
export function usePushRenewal(signedIn) {
  useEffect(() => {
    if (signedIn) pushState().catch(() => {});
  }, [signedIn]);
}

// signOut ends this device's notifications (Settings › Turn off), then the
// session. An SSO session also ends at the provider, which sends the browser
// back here.
export async function signOut() {
  await disablePush().catch(() => {});
  const r = await fetch("/api/logout", { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" } });
  const out = r.status === 200 ? await r.json().catch(() => null) : null;
  if (out?.redirect) location.assign(out.redirect); else location.reload();
}

export default function App() {
  const theme = useTheme();
  const [auth, setAuth] = useState({ state: "checking", message: "" });
  const [route, setRoute] = useState(() => parseRoute(location.hash));
  const routeNow = useRef(route); // for the inbox loop, which outlives renders
  routeNow.current = route;
  const [inbox, setInbox] = useState({ items: [], version: 0, loaded: false, updated: null });
  const [activity, setActivity] = useState(null);
  const reloadActivity = useRef(() => {});
  const [connected, setConnected] = useState(true);
  // Who is signed in; admin decides the Settings and Sign-in pages (broker/admin.go).
  const [me, setMe] = useState(null);
  const [live, setLive] = useState("");
  const [termShown, setTermShown] = useState(null); // the tmux window the framed terminal shows
  const seen = useRef(new Set());
  const answered = useRef(new Set()); // requests answered from this page

  const signedOut = useCallback(() => setAuth({ state: "out", message: "Your sign-in ended. Sign in again with the inbox token." }), []);

  useEffect(() => {
    trackHistory(); // Back closes the topmost layer first (lib/history.js)
    const on = () => setRoute(parseRoute(location.hash));
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, []);

  // Sign-in link from stackctl: #token=… (fragments never reach the server).
  useEffect(() => {
    (async () => {
      const m = location.hash.match(/token=([A-Za-z0-9_-]{16,256})/);
      if (m) { history.replaceState(null, "", location.pathname); setRoute(parseRoute("")); await signIn(m[1]).catch(() => false); }
      const ok = await fetch("/api/session", { credentials: "same-origin" }).then((r) => r.ok).catch(() => false);
      setAuth({ state: ok ? "in" : "out", message: "" });
    })();
  }, []);

  useEffect(() => {
    if (auth.state !== "in") { setMe(null); return; }
    api("/api/me").then(setMe).catch(() => setMe({ admin: false }));
  }, [auth.state]);
  usePushRenewal(auth.state === "in");

  // Inbox: long-poll, the broker answers when something changes.
  useEffect(() => {
    if (auth.state !== "in") return;
    let stop = false;
    let cleanup = () => {};
    (async () => {
      let version = 0;
      let first = true;
      // A phone waking up, a changed network or a restarting broker fails a
      // request or two: only failures for longer than BROKER_GRACE count.
      let failingSince = 0;
      let retryNow = () => {};
      const wake = () => retryNow();
      onRetry(wake);
      window.addEventListener("online", wake);
      document.addEventListener("visibilitychange", wake);
      cleanup = () => { window.removeEventListener("online", wake); document.removeEventListener("visibilitychange", wake); };
      while (!stop) {
        try {
          // The broker answers within 25 s; a request still open after 40 s hangs on a dead connection.
          const d = await api(`/api/inbox?since=${version}&wait=25`, undefined, undefined, timeoutSignal(40000));
          if (stop) return;
          version = d.version;
          failingSince = 0;
          setConnected(true);
          const items = d.items || [];
          for (const it of items) {
            if (!seen.current.has(it.id)) {
              seen.current.add(it.id);
              if (!first) {
                // The agent's given name and the inbox's word for the request (Decision, Question, 2 open points).
                const text = `${requestWord(it)} from ${agentName(it.agent)}${it.summary ? `: ${it.summary}` : ""}`;
                setLive(`New request. ${text}`);
                // Visible too, unless you are already where it shows.
                const r = routeNow.current;
                const here = r.page === "inbox" || (r.page === "chat" && r.chat?.id === it.sessionId);
                if (!here) toast(text.length > 140 ? `${text.slice(0, 139)}…` : text, { href: `#/inbox/r/${it.id}`, label: "Open" });
              }
            }
          }
          first = false;
          setInbox({ items, version, loaded: true, updated: new Date() });
        } catch (e) {
          if (e instanceof SignedOut) { signedOut(); return; }
          if (stop) return;
          failingSince ||= Date.now();
          if (Date.now() - failingSince >= BROKER_GRACE) setConnected(false);
          // Soon after the first failure, then every 3 s; at once when the page comes back.
          await new Promise((r) => { const t = setTimeout(r, Date.now() - failingSince < BROKER_GRACE ? 1000 : 3000); retryNow = () => { clearTimeout(t); r(); }; });
          retryNow = () => {};
        }
      }
    })();
    return () => { stop = true; cleanup(); };
  }, [auth.state, signedOut]);

  // The broker not answering: the banner (BrokerBanner) and every region read
  // it from the connection store; a short toast says when it answers again.
  const wasDown = useRef(false);
  useEffect(() => {
    const down = auth.state === "in" && !connected;
    storeConnected(!down);
    if (!down && wasDown.current) toast("The session broker answers again.");
    wasDown.current = down;
  }, [connected, auth.state]);
  const loadActivity = useRef(() => {});
  useEvent("activity", () => loadActivity.current(), 250);
  // Activity: what the sessions do, every few seconds.
  useEffect(() => {
    if (auth.state !== "in") return;
    let stop = false;
    const load = () => api("/api/activity").then((d) => { if (stop) return; setAgentLooks(d?.agents); setActivity(d); }).catch((e) => e instanceof SignedOut && signedOut());
    // After a new session: now, and again once its relay has reported it.
    reloadActivity.current = () => { load(); setTimeout(load, 1500); setTimeout(load, 4000); };
    loadActivity.current = load;
    load();
    // Live updates say when a session changed; without them, every 4 s.
    let n = 0;
    const t = setInterval(() => { n++; if (!eventsLive() || n % 5 === 0) load(); }, 4000);
    return () => { stop = true; clearInterval(t); };
  }, [auth.state, signedOut]);

  useEffect(() => {
    const n = inbox.items.length;
    document.title = `${n ? `(${n}) ` : ""}${PAGE_TITLES[route.page] || "Agents"} · marathon`;
  }, [inbox.items.length, route.page]);

  // Keyboard: ↑ ↓ (or j k) walk the inbox, n starts a session.
  useEffect(() => {
    const onKey = (e) => {
      if (auth.state !== "in" || e.target.closest("input, textarea, select, [role=radio], [role=checkbox]") || e.altKey || e.ctrlKey || e.metaKey) return;
      if (e.key === "n" && !route.panel) { e.preventDefault(); location.hash = `#/${route.page}/new`; return; }
      if (route.page !== "inbox" || !inbox.items.length) return;
      const ids = inbox.items.map((it) => it.id);
      const at = route.panel?.type === "item" ? ids.indexOf(route.panel.id) : -1;
      // Walking the open requests keeps one history entry for the panel, so Back closes it.
      const go = (h) => { if (at >= 0) replaceHash(h); else location.hash = h; };
      if (e.key === "ArrowDown" || e.key === "j") { e.preventDefault(); go(`#/inbox/r/${ids[Math.min(ids.length - 1, at + 1)]}`); }
      if (e.key === "ArrowUp" || e.key === "k") { e.preventDefault(); go(`#/inbox/r/${ids[Math.max(0, at - 1)]}`); }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [auth.state, route, inbox.items]);

  // Closing a panel goes back to its page (Back then leaves the page, it does
  // not open the panel again); a panel the address has already left is closed.
  const closePanel = useCallback(() => { if (parseRoute(location.hash).panel) leaveTo(`#/${route.page}`); }, [route.page]);
  const afterAnswer = useCallback((id) => {
    answered.current.add(id);
    const next = inbox.items.find((it) => it.id !== id && !answered.current.has(it.id) && it.kind !== "idle")
      || inbox.items.find((it) => it.id !== id && !answered.current.has(it.id));
    if (next) replaceHash(`#/inbox/r/${next.id}`); else leaveTo("#/inbox");
  }, [inbox.items]);
  // A reply is confirmed when its request disappears: then move on, not "closed".
  useEffect(() => {
    const id = route.panel?.type === "item" ? route.panel.id : null;
    if (id && inbox.loaded && answered.current.has(id) && !inbox.items.some((it) => it.id === id)) afterAnswer(id);
  }, [inbox, route, afterAnswer]);

  const waiting = inbox.items.length;
  // The phone's tab bar: not on the conversation (its composer sits there) or under an open panel.
  const tabBar = auth.state === "in" && route.page !== "chat" && route.page !== "terminal" && !route.panel;
  // The conversation and the terminal draw their own top bar on phones (Back, title, actions).
  const ownTopBar = auth.state === "in" && (route.page === "chat" || route.page === "terminal");
  useEffect(() => {
    const root = document.documentElement;
    if (ownTopBar) root.dataset.topbar = "own"; else delete root.dataset.topbar;
    return () => { delete root.dataset.topbar; };
  }, [ownTopBar]);
  return (
    <>
      <a href="#main" className="absolute -top-24 left-2 z-toast rounded-md bg-surface px-3 py-2 text-fg focus:top-2">Skip to the content</a>
      {auth.state !== "out" && (
        <TopBar route={route} signedIn={auth.state === "in"} ownBar={ownTopBar} />
      )}

      {auth.state === "out" && <LoginPage message={auth.message} onSignedIn={() => setAuth({ state: "in", message: "" })} />}
      {auth.state === "in" && (
        <div className="sm:flex">
          <SideNav page={route.page} chat={route.chat || null} terminal={route.page === "terminal" ? termShown || route.terminal : null} activity={activity} waiting={waiting} admin={!!me?.admin} connected={connected} onSignOut={signOut} />
          {/* In landscape the notch's inset on the right keeps the pages clear of it (Mobile 4.5); the side navigation takes the left one. From 640px the status bar's inset (a home-screen app on a tablet) is --top-h. */}
          <div className="min-w-0 flex-1 sm:pt-(--top-h) sm:pr-[env(safe-area-inset-right)]">
          {route.page !== "chat" && route.page !== "terminal" && <HostJobBar page={route.page} className="mx-3 mt-3 sm:mx-6 sm:mt-6" />}
          {route.page !== "chat" && route.page !== "terminal" && <BrokerBanner className="mx-3 mt-3 sm:mx-6 sm:mt-6" />}
          {route.page === "agents" && <AgentsPage activity={activity} theme={theme} admin={!!me?.admin} />}
          {route.page === "inbox" && <InboxPage items={inbox.items} updated={inbox.updated} openId={route.panel?.id} panelOpen={!!route.panel} />}
          {route.page === "usage" && <UsagePage range={route.range} metric={route.metric} onSignedOut={signedOut} />}
          {route.page === "terminal" && <TerminalFrame key={route.terminal.mode} {...route.terminal} at={route} onShown={setTermShown} />}
          {route.page === "chat" && <div className="relative max-sm:pl-target-touch"><div className="sm:hidden"><ChatRail activity={activity} agent={route.chat.agent} session={route.chat.id} /></div><ChatPage agent={route.chat.agent} session={route.chat.id} from={route.chat.from} activity={activity} inbox={inbox.items} onSignedOut={signedOut} /></div>}
          {route.page === "sessions" && <SessionsPage activity={activity} query={route.query} open={route.panel?.type === "session" ? route.panel : null} onSignedOut={signedOut} />}
          {route.page === "mcp" && <MCPPage onSignedOut={signedOut} />}
          {route.page === "signin" && (me?.admin ? <SignInSettingsPage onSignedOut={signedOut} /> : me && <AdminOnly />)}
          {route.page === "settings" && <SettingsPage admin={me ? !!me.admin : undefined} onSignedOut={signedOut} />}
          {route.page === "channels" && <ChannelsPage onSignedOut={signedOut} />}
          {route.page === "artifacts" && <ArtifactsPage slug={route.slug} admin={!!me?.admin} onSignedOut={signedOut} />}
          {route.page === "teams" && <TeamsPage activity={activity} admin={!!me?.admin} onSignedOut={signedOut} />}
          <AppSwitcher activity={activity} page={route.page} chat={route.chat || null} />
          {route.page === "containers" && <ContainersPage activity={activity} admin={!!me?.admin} jobId={route.panel?.type === "job" ? route.panel.id : ""} onSignedOut={signedOut} />}
          {route.panel?.type === "item" && inbox.loaded && (
            <ItemPanel item={inbox.items.find((it) => it.id === route.panel.id)} onClose={closePanel} onDone={afterAnswer}
              onReplied={(id) => answered.current.add(id)} onSignedOut={signedOut} />
          )}
          {route.panel?.type === "new" && <NewSessionPanel agent={route.panel.agent} team={route.panel.team} onClose={closePanel} onStarted={(started) => {
            reloadActivity.current();
            openStarted(started, `#/${route.page}`);
          }} onSignedOut={signedOut} />}
          </div>
        </div>
      )}
      {tabBar && (
        <>
          <div className="h-[calc(64px+env(safe-area-inset-bottom))] sm:hidden" aria-hidden />
          <TabBar page={route.page} waiting={waiting} admin={!!me?.admin} connected={connected} onSignOut={signOut} activity={activity} />
        </>
      )}
      <Toaster aboveNav={tabBar} />
      <div aria-live="polite" className="sr-only">{live}</div>
    </>
  );
}

// TopBar: the phone's top bar (Mobile 3.1), below the status bar's inset: the
// symbol, the page's name and Find a session; Sign out is under More. The
// conversation and the terminal are child pages with a top bar of their own
// (Back, title, actions), so there only the inset's strip is left. From 640px
// the side navigation takes over (signed in), else the wordmark shows while
// the sign-in is checked.
function TopBar({ route, signedIn, ownBar }) {
  const phone = useMedia(PHONE);
  if (ownBar) return <div className="sticky top-0 z-topbar h-(--top-h) bg-nav sm:hidden" aria-hidden />;
  return (
    <header className={`sticky top-0 z-topbar flex h-[calc(var(--topbar-h)+env(safe-area-inset-top))] items-center gap-1 bg-nav px-safe-1 pt-safe-top text-nav-fg sm:px-safe-4 ${signedIn ? "sm:hidden" : ""}`}>
      <span className="grid size-target-touch shrink-0 place-items-center">
        <img src="/brand/marathon-wordmark-dark.svg" alt="marathon" width="119" height="22" className="h-[22px] w-auto max-sm:hidden" />
        <img src="/brand/marathon-symbol-small-dark.svg" alt="marathon" width="24" height="24" className="size-6 sm:hidden" />
      </span>
      {signedIn && <p className="m-0 min-w-0 flex-1 truncate text-section text-nav-active">{PAGE_TITLES[route.page] || "Agents"}</p>}
      {signedIn && phone && (
        <button type="button" onClick={() => window.dispatchEvent(new Event(FIND_SESSION))} aria-label="Find a session"
          className="grid size-target-touch shrink-0 place-items-center rounded-md text-nav-fg hover:bg-nav-hover hover:text-nav-active">
          <Search className="size-5" aria-hidden />
        </button>
      )}
    </header>
  );
}
