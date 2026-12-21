import { useCallback, useEffect, useRef, useState } from "react";
import { ChevronLeft, Keyboard, LoaderCircle, PanelRight, Unplug } from "lucide-react";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { WebLinksAddon } from "@xterm/addon-web-links";
import { ClipboardAddon } from "@xterm/addon-clipboard";
import { copyText } from "@/lib/clipboard";
import { ClipSheet, readClipboard, screenText } from "@/components/termclip";
import { gestureGate, pasteLines, sanitizePaste } from "@/lib/termpaste";
import { ConfirmDialog } from "@/components/ui/dialog";
import "@xterm/xterm/css/xterm.css";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { AgentChip } from "@/components/common";
import { SessionRail, Switcher } from "@/components/switcher";
import { LivePane } from "@/components/livepane";
import { PANE_WIDTH, PaneResizer } from "@/components/resize";
import { api, SignedOut } from "@/lib/api";
import { findPaths, portLinkHref, rewriteAgentURL, viewerHref } from "@/lib/agentlinks";
import { flattenSessions, touchMru } from "@/lib/sessions";
import { chatHash } from "@/lib/format";
import { useTeams } from "@/lib/teams";
import { useTranscript } from "@/lib/transcript";

// An agent's tmux in the browser: the host worker attaches it in a pty (like
// stackctl's embedded terminal) and the broker connects it here over a
// WebSocket. Detaching ends only this view; tmux and Claude keep running.
// Page: /terminal.html#agent=<agent>&pane=%3&back=<page> (the pane of a session,
// or without pane for the whole tmux; mode=login runs claude auth login instead).

// What phone keyboards lack: Esc, Tab, Ctrl, paste and copy, arrows, the tmux prefix.
const KEYS = [
  ["Esc", "\x1b"], ["Tab", "\t"], ["Ctrl", null], ["^C", "\x03"], ["Paste", "paste"], ["Copy", "copy"], ["^B", "\x02"],
  ["←", "\x1b[D"], ["↑", "\x1b[A"], ["↓", "\x1b[B"], ["→", "\x1b[C"], ["PgUp", "\x1b[5~"], ["PgDn", "\x1b[6~"],
];

const LEGEND = [
  ["Leave", [["Detach", "back to the page; the sessions keep running"], ["^b d", "detach (same)"]]],
  // Each Claude session is a window; in this view tmux's session keys move between them too.
  ["Sessions", [["^b C", "new agent session"], ["^b c", "new shell window"], ["^b n / p", "next / previous"], ["^b ) / (", "next / previous (same)"], ["^b 0…9", "go to"], ["^b w / s", "pick from the list"]]],
  ["Split view", [["^b % / \"", "split │ / ─"], ["^b ←↑→↓", "move between the parts"], ["^b z / x", "zoom / close a part"]]],
  ["Scroll", [["^b [", "scroll (q ends)"], ["PgUp / PgDn", "in scroll mode"]]],
  ["Claude Code", [["Esc", "interrupt the agent"], ["Esc Esc", "rewind / edit"], ["/", "slash commands"], ["Shift+Tab", "permission mode"]]],
];

const css = (v) => getComputedStyle(document.documentElement).getPropertyValue(v).trim();

// openLink opens a link in a new tab. A URL to one of the agent's own ports goes
// through the forwarded host port; a local URL on another port opens through
// the broker, which lends it a spare host port (portLinkHref). ports: the
// agent's [{port, host}], or null.
export function openLink(uri, agent, ports, onNotice) {
  if (!/^https?:\/\//i.test(uri)) return;
  // ports null: not loaded (yet). A local URL must not open a dead tab then.
  const r = rewriteAgentURL(uri, agent, ports || [{ port: -1, host: 0 }], location);
  if (!ports && r) { onNotice?.("Ports are not loaded yet; try the link again in a moment"); return; }
  if (r?.notice) { window.open(portLinkHref(uri, agent), "_blank", "noopener"); return; }
  window.open(r?.url || uri, "_blank", "noopener");
}

// mode "login": the host worker runs claude auth login in the agent instead of tmux.
// keyHandler(e) -> true takes a key away from the shell (the session switcher);
// onPane(%N) reports the pane tmux shows (its title stack-pane:%N); rail is
// drawn over the terminal's left edge; sessionTitle names the current session;
// details is the session pane on the right, which onDetails opens and closes.
// embedded: framed in the web UI (#/terminal/…, components/terminalframe.jsx):
// links leave the frame for the page around it, and the rail is the phone's
// only, as the page's navigation lists the sessions from 640 px up.
export function TerminalPage({ agent, pane, back, mode, standalone, embedded, keyHandler, onPane, rail, sessionTitle, connectKey, details, detailsOpen, onDetails }) {
  const keyRef = useRef(keyHandler);
  keyRef.current = keyHandler;
  const paneRef = useRef(onPane);
  paneRef.current = onPane;
  const box = useRef(null);
  const term = useRef(null);
  const ws = useRef(null);
  const [state, setState] = useState("connecting"); // connecting | open | closed
  const [reason, setReason] = useState("");
  const [ctrl, setCtrl] = useState(false);
  const [legend, setLegend] = useState(false);
  const [clip, setClip] = useState(null); // null | { mode: "paste" } | { mode: "copy", text }
  const ctrlRef = useRef(false);
  const [copied, setCopied] = useState(false);
  const [notice, setNotice] = useState("");
  const portsRef = useRef(null);
  ctrlRef.current = ctrl;
  // Clipboard text an agent sent (OSC 52) without a user action: offered in the Copy sheet.
  const [offered, setOffered] = useState("");
  const [pasteAsk, setPasteAsk] = useState(""); // a paste of several lines, waiting for OK
  const [linkAsk, setLinkAsk] = useState(""); // an OSC 8 link's target, waiting for OK
  const gesture = useRef(null);
  gesture.current ||= gestureGate();

  // paste: every paste into the terminal goes here (lib/termpaste.js). No
  // control characters reach it, and several lines wait for a confirmation.
  const paste = useCallback((text) => {
    const clean = sanitizePaste(text);
    if (!clean) return;
    if (pasteLines(clean) > 1) { setPasteAsk(clean); return; }
    term.current?.paste(clean);
    term.current?.focus();
  }, []);
  const pasteRef = useRef(paste);
  pasteRef.current = paste;

  // The agent's forwarded ports, once per agent: the links to them need the map.
  useEffect(() => {
    portsRef.current = null;
    api(`/api/ports?agent=${encodeURIComponent(agent)}`)
      .then((d) => { portsRef.current = Array.isArray(d?.agents?.[agent]) ? d.agents[agent] : []; })
      .catch((e) => { if (e instanceof SignedOut) page().replace("/#/agents"); }); // other errors: ports stay unknown
  }, [agent]);
  useEffect(() => {
    if (!notice) return;
    const id = setTimeout(() => setNotice(""), 6000);
    return () => clearTimeout(id);
  }, [notice]);
  useEffect(() => {
    if (!offered) return;
    const id = setTimeout(() => setOffered(""), 60000);
    return () => clearTimeout(id);
  }, [offered]);

  useEffect(() => {
    setState("connecting");
    setReason("");
    const open = (uri) => openLink(uri, agent, portsRef.current, setNotice);
    const t = new Terminal({
      fontFamily: '"IBM Plex Mono", ui-monospace, monospace', fontSize: 13, cursorBlink: true, scrollback: 5000,
      allowProposedApi: false, macOptionIsMeta: true,
      // OSC 8 hyperlinks (e.g. from Claude Code) open in a new tab once the
      // user saw their target: the text shown can name another place.
      linkHandler: { activate: (e, uri) => { if (/^https?:\/\//i.test(uri)) setLinkAsk(uri); } },
      theme: { background: css("--nav-bg") || "#0f1724", foreground: "#e6eaf0", cursor: css("--brand") || "#5c95f2", selectionBackground: "#2a3a5c" },
    });
    const fit = new FitAddon();
    t.loadAddon(fit);
    t.loadAddon(new WebLinksAddon((e, uri) => open(uri))); // plain URLs
    // Absolute paths (optionally :line:col) open in the file viewer, in a new tab.
    const paths = t.registerLinkProvider({
      provideLinks(y, done) {
        const text = t.buffer.active.getLine(y - 1)?.translateToString(true) || "";
        const links = findPaths(text).map((h) => ({
          range: { start: { x: h.start + 1, y }, end: { x: h.end, y } },
          text: text.slice(h.start, h.end),
          activate: () => window.open(viewerHref(agent, h.path, h.line), "_blank", "noopener"),
        }));
        done(links.length ? links : undefined);
      },
    });
    // tmux copies (mouse drag, copy mode) arrive as OSC 52: to the clipboard,
    // but only right after the user acted on this terminal. Any process in the
    // agent can send OSC 52 (agents/tmux.conf's buffer hooks pass tmux buffers
    // on); without a user action its text is only offered in the Copy sheet.
    // Reading the clipboard through OSC 52 stays off.
    t.loadAddon(new ClipboardAddon(undefined, {
      readText: async () => "",
      writeText: async (_sel, text) => {
        if (!gesture.current.recent()) { setOffered(text); setNotice("The agent wanted to set the clipboard"); return; }
        if (await copyText(text)) { setCopied(true); setTimeout(() => setCopied(false), 1500); }
      },
    }));
    t.open(box.current);
    const el = box.current;
    const mark = () => gesture.current.mark();
    // The browser's paste (Ctrl+V, the context menu) goes through paste() too, not xterm's own.
    const onPaste = (e) => {
      e.preventDefault(); e.stopPropagation();
      const text = e.clipboardData?.getData("text/plain");
      if (text) pasteRef.current(text);
    };
    for (const ev of ["keydown", "mouseup", "touchend"]) el.addEventListener(ev, mark, true);
    el.addEventListener("paste", onPaste, true);
    fit.fit();
    term.current = t;
    t.attachCustomKeyEventHandler((e) => !keyRef.current?.(e));
    const onTitle = t.onTitleChange((title) => {
      const m = /^stack-pane:(%\d+)$/.exec(title || "");
      if (m) paneRef.current?.(m[1]);
    });

    const enc = new TextEncoder();
    const url = `${location.protocol === "https:" ? "wss" : "ws"}://${location.host}/api/term?agent=${encodeURIComponent(agent)}` +
      `${pane ? `&pane=${encodeURIComponent(pane)}` : ""}${mode ? `&mode=${encodeURIComponent(mode)}` : ""}&cols=${t.cols}&rows=${t.rows}`;
    const sock = new WebSocket(url);
    sock.binaryType = "arraybuffer";
    ws.current = sock;
    const send = (s) => { if (sock.readyState === WebSocket.OPEN) sock.send(enc.encode(s)); };
    sock.onopen = () => { setState("open"); t.focus(); };
    sock.onmessage = (e) => { if (e.data instanceof ArrayBuffer) t.write(new Uint8Array(e.data)); };
    sock.onclose = (e) => {
      setState("closed");
      setReason(e.reason || (e.code === 1006 ? "The connection to the broker was lost." : "The terminal ended."));
    };
    const onData = t.onData((d) => {
      if (ctrlRef.current && d.length === 1) { // sticky Ctrl from the key bar
        const c = d.toUpperCase().charCodeAt(0);
        if (c >= 64 && c <= 95) d = String.fromCharCode(c - 64);
        setCtrl(false);
      }
      send(d);
    });
    const onResize = t.onResize(({ cols, rows }) => {
      if (sock.readyState === WebSocket.OPEN) sock.send(JSON.stringify({ type: "resize", cols, rows }));
    });
    const ro = new ResizeObserver(() => { try { fit.fit(); } catch { /* not visible */ } });
    ro.observe(box.current);
    term.sendKey = send;
    return () => {
      for (const ev of ["keydown", "mouseup", "touchend"]) el.removeEventListener(ev, mark, true);
      el.removeEventListener("paste", onPaste, true);
      ro.disconnect(); paths.dispose(); onTitle.dispose(); onData.dispose(); onResize.dispose(); sock.onopen = sock.onmessage = sock.onclose = null; sock.close(1000, "detached"); t.dispose(); };
  }, [agent, pane, mode, connectKey]);

  const closeClip = () => { setClip(null); term.current?.focus(); };
  const key = async (seq) => {
    gesture.current.mark();
    if (seq === null) { setCtrl((c) => !c); term.current?.focus(); return; }
    if (seq === "copy") { if (term.current) setClip({ mode: "copy", text: screenText(term.current) }); return; }
    if (seq === "paste") { // read the clipboard where the page may (https), else the paste box
      const text = await readClipboard();
      if (text) paste(text); else setClip({ mode: "paste" });
      return;
    }
    term.current?.sendKey?.(seq);
    term.current?.focus();
  };
  const detach = () => { ws.current?.close(1000, "detached"); page().href = back; };

  return (
    <main id="main" className={`flex ${standalone ? "h-dvh" : "h-[calc(100dvh-var(--top-h))]"} flex-col bg-nav`}>
      <header className="flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-nav-line px-3 py-2 text-nav-fg sm:px-4">
        <a href={back} target="_top" className="flex items-center gap-0.5 text-label text-nav-fg no-underline hover:text-nav-active"><ChevronLeft className="size-4" aria-hidden />Back</a>
        <span className="rounded-sm bg-surface px-1.5 py-0.5"><AgentChip agent={agent} /></span>
        <h1 className="m-0 text-label font-normal text-nav-fg">{mode === "login" ? <>Claude login <code className="text-data" translate="no">claude auth login</code></> : "Terminal"}</h1>
        {sessionTitle && <span data-session-title className="min-w-0 max-w-[40ch] truncate text-table text-nav-active">{sessionTitle}</span>}
        {state === "connecting" && <Badge tone="info"><LoaderCircle className="animate-spin" aria-hidden />Connecting</Badge>}
        {state === "open" && <Badge tone="success">Connected</Badge>}
        {state === "closed" && <Badge tone="neutral">Ended</Badge>}
        {copied && <Badge tone="info">Copied</Badge>}
        {notice && <Badge tone="warning" role="status">{notice}</Badge>}
        {offered && (
          <Button variant="ghost" size="sm" className="text-nav-fg hover:bg-nav-hover hover:text-nav-active"
            onClick={() => { setClip({ mode: "copy", text: offered, offered: true }); setOffered(""); }}>
            Show the agent's text
          </Button>
        )}
        <span className="flex-1" />
        <Button variant="ghost" size="sm" className="text-nav-fg hover:bg-nav-hover hover:text-nav-active" aria-pressed={legend} onClick={() => setLegend((l) => !l)}>
          <Keyboard />Shortcuts
        </Button>
        {onDetails && (
          <Button variant="ghost" size="sm" className="text-nav-fg hover:bg-nav-hover hover:text-nav-active" aria-label="Session details" title="Session details"
            aria-pressed={!!detailsOpen} onClick={onDetails}>
            <PanelRight /><span className="max-sm:hidden">Details</span>
          </Button>
        )}
        <Button size="sm" onClick={detach}><Unplug />Detach</Button>
      </header>

      {state === "closed" && (
        <p role="alert" className="m-0 border-b border-nav-line bg-danger-soft px-4 py-2 text-table text-fg">
          {reason} The terminal and its sessions keep running. <a href={back} target="_top" className="text-brand">Back</a> or reload to attach again.
        </p>
      )}

      <div className="relative flex min-h-0 flex-1">
        {rail && <div className={embedded ? "sm:hidden" : undefined}>{rail}</div>}
        {/* The collapsed rail's own column: xterm measures its box including
            padding, so the rail gets real width instead of a padding. */}
        {rail && <div data-rail-space="" aria-hidden className={`w-target-touch shrink-0 ${embedded ? "sm:hidden" : ""}`} />}
        <div ref={box} className="min-w-0 flex-1 p-1.5" aria-label={`Terminal of ${agent}`} />
        {legend && (
          <aside className="w-64 shrink-0 overflow-y-auto border-l border-nav-line p-3 text-caption text-nav-fg max-sm:hidden" aria-labelledby="term-keys">
            <h2 id="term-keys" className="m-0 mb-2 text-label text-nav-active">Terminal shortcuts</h2>
            <p className="m-0 mb-3 text-nav-fg/70">^b = Ctrl-b, then the key</p>
            {LEGEND.map(([title, rows]) => (
              <section key={title} className="mb-3">
                <h3 className="m-0 mb-1 text-label text-nav-active">{title}</h3>
                <dl className="m-0 grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5">
                  {rows.map(([k, v]) => [<dt key={`k${k}`} className="font-mono text-nav-active">{k}</dt>, <dd key={`v${k}`} className="m-0">{v}</dd>])}
                </dl>
              </section>
            ))}
          </aside>
        )}
        {details}
        {clip && <ClipSheet mode={clip.mode} text={clip.text} offered={clip.offered} onSend={paste} onClose={closeClip} />}
      </div>

      <ConfirmDialog open={!!pasteAsk} title={`Paste ${pasteLines(pasteAsk)} lines?`} action="Paste"
        onConfirm={() => { const t = pasteAsk; setPasteAsk(""); term.current?.paste(t); term.current?.focus(); }}
        onCancel={() => { setPasteAsk(""); term.current?.focus(); }}>
        <p className="m-0 mb-2">The terminal gets this text as one paste. Paste only what you expect to run.</p>
        <pre className="m-0 max-h-48 overflow-auto rounded-md border border-line bg-sunken p-2 font-mono text-caption whitespace-pre-wrap break-all text-fg">{pasteAsk}</pre>
      </ConfirmDialog>
      <ConfirmDialog open={!!linkAsk} title="Open this link?" action="Open"
        onConfirm={() => { const u = linkAsk; setLinkAsk(""); openLink(u, agent, portsRef.current, setNotice); }}
        onCancel={() => { setLinkAsk(""); term.current?.focus(); }}>
        <p className="m-0 mb-2">The link in the terminal goes to:</p>
        <p className="m-0 font-mono text-caption break-all text-fg" data-link-target>{linkAsk}</p>
      </ConfirmDialog>

      <nav aria-label="Keys" className="flex gap-1 pointer-coarse:gap-2 overflow-x-auto border-t border-nav-line px-2 pt-1.5 pb-safe [scrollbar-width:none]">
        {KEYS.map(([label, seq]) => (
          <button key={label} type="button" onMouseDown={(e) => e.preventDefault()} onClick={() => key(seq)}
            aria-pressed={seq === null ? ctrl : undefined}
            className={`h-9 min-w-target-touch shrink-0 rounded-md pointer-coarse:h-target-touch border px-2 text-data ${seq === null && ctrl ? "border-brand bg-brand text-brand-ink" : "border-nav-line bg-nav-hover text-nav-active hover:bg-nav-line"}`}>
            {label}
          </button>
        ))}
      </nav>
    </main>
  );
}

// The terminal page with the session switcher: the agent and pane come from
// the hash (#agent=…&pane=%N&back=…) and change in place; the running
// sessions from /api/activity; the current session follows tmux's title.
function hashParams() {
  const p = new URLSearchParams(location.hash.replace(/^#/, ""));
  return { agent: p.get("agent") || "", pane: p.get("pane") || "", back: p.get("back") || "/#/agents", mode: p.get("mode") === "login" ? "login" : "", embedded: p.get("embed") === "1" };
}

// page: the window the web UI's pages are in, the one around the frame when framed.
function page() {
  try { if (window.top !== window && window.top.location.origin === location.origin) return window.top.location; } catch { /* another origin */ }
  return location;
}

// The pane beside a conversation, here beside the terminal: the current
// session's browser, VMs, containers and what it worked with (livepane.jsx).
const DETAILS_KEY = "marathon.terminal.details";
// One function for good: useTranscript polls anew whenever onSignedOut changes.
const signedOut = () => page().replace("/#/agents");

function SessionDetails({ agent, session, cwd, onClose }) {
  const { entries } = useTranscript(agent, session, 5000, signedOut);
  return (
    <div className="relative shrink-0 border-l border-nav-line max-lg:absolute max-lg:inset-0 max-lg:z-sheet lg:w-(--live-pane-w)">
      <PaneResizer label="Resize the pane" cssVar={PANE_WIDTH.cssVar} storageKey={PANE_WIDTH.storageKey} className="max-lg:hidden" />
      <LivePane key={`${agent}/${session}`} agent={agent} session={session} entries={entries} live cwd={cwd} onClose={onClose} />
    </div>
  );
}

export function TerminalWithSwitcher() {
  const [p, setP] = useState(hashParams);
  const [activity, setActivity] = useState(null);
  const [shown, setShown] = useState(""); // the pane tmux reports, "" until it does
  const [connectKey, setConnectKey] = useState(0); // bumped to reconnect to the same agent and pane
  const keyTarget = useRef(null);
  const teams = useTeams();
  const [details, setDetails] = useState(() => { try { return localStorage.getItem(DETAILS_KEY) === "1"; } catch { return false; } });
  const showDetails = (on) => { setDetails(on); try { localStorage.setItem(DETAILS_KEY, on ? "1" : "0"); } catch { /* storage blocked */ } };

  useEffect(() => {
    const onHash = () => { setP(hashParams()); setShown(""); };
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, []);
  useEffect(() => {
    let stop = false;
    const load = () => api("/api/activity").then((d) => !stop && setActivity(d)).catch(() => {});
    load();
    const t = setInterval(load, 4000);
    return () => { stop = true; clearInterval(t); };
  }, []);

  const sessions = flattenSessions(activity);
  const pane = shown || p.pane;
  const current = sessions.find((s) => s.agent === p.agent && pane && s.pane === pane);
  const currentKey = current?.key || "";
  useEffect(() => {
    if (!currentKey) return undefined;
    const t = setTimeout(() => touchMru(currentKey), 2000);
    return () => clearTimeout(t);
  }, [currentKey]);

  const go = useCallback((agent, paneId) => {
    const q = new URLSearchParams({ agent, back: p.back });
    if (paneId) q.set("pane", paneId);
    if (p.embedded) q.set("embed", "1");
    if (agent === p.agent && (paneId || "") === p.pane) setConnectKey((k) => k + 1); // same hash: no hashchange
    location.replace(`#${q}`);
    setP(hashParams()); setShown("");
  }, [p.agent, p.pane, p.back, p.embedded]);
  const pick = useCallback((s) => {
    if (s.pane) go(s.agent, s.pane);
    else page().href = `/${chatHash(encodeURIComponent(s.agent), encodeURIComponent(s.sessionId), p.back)}`;
  }, [go, p.back]);

  // Framed: say which window shows, and go where the page around asks.
  const embedded = p.embedded && window.parent !== window;
  useEffect(() => {
    if (embedded && p.mode !== "login") window.parent.postMessage({ type: "marathon-terminal", agent: p.agent, pane }, location.origin);
  }, [embedded, p.agent, p.mode, pane]);
  useEffect(() => {
    if (!embedded) return undefined;
    const on = (e) => {
      if (e.origin !== location.origin || e.source !== window.parent || e.data?.type !== "marathon-terminal-go") return;
      if (typeof e.data.agent === "string" && typeof e.data.pane === "string") go(e.data.agent, e.data.pane);
    };
    window.addEventListener("message", on);
    return () => window.removeEventListener("message", on);
  }, [embedded, go]);

  useEffect(() => { if (embedded) return; document.title = `Terminal ${p.agent}${current ? ` · ${current.title}` : ""} · marathon`; }, [embedded, p.agent, current?.title]);
  const switching = p.mode !== "login";
  const cwd = activity?.agents?.find((a) => a.agent === p.agent)?.sessions?.find((s) => s.sessionId === current?.sessionId)?.cwd || "";
  return (
    <>
      <TerminalPage agent={p.agent} pane={p.pane} back={p.back} mode={p.mode} standalone embedded={embedded}
        keyHandler={switching ? (e) => keyTarget.current?.(e) || false : undefined}
        onPane={setShown} sessionTitle={current?.title || ""} connectKey={connectKey}
        onDetails={switching ? () => showDetails(!details) : undefined} detailsOpen={details}
        details={switching && details && current ? <SessionDetails agent={current.agent} session={current.sessionId} cwd={cwd} onClose={() => showDetails(false)} /> : null}
        rail={switching ? <SessionRail sessions={sessions} current={currentKey} onPick={pick} onAgent={(a) => go(a, "")}
          teams={teams.teams} onAddToTeam={teams.add} onLeaveTeam={teams.leave} teamError={teams.error} /> : null} />
      {switching && <Switcher sessions={sessions} current={currentKey} onPick={pick} keyTarget={keyTarget} />}
    </>
  );
}
