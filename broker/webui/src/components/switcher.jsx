import { useEffect, useMemo, useRef, useState } from "react";
import { Pin, PinOff, SquareTerminal } from "lucide-react";
import { agentNumber } from "@/lib/format";
import { orderByMru, readMru } from "@/lib/sessions";
import { createSwitchKeys } from "@/lib/switchkeys";
import { spawnedTask } from "@/lib/teams";
import { Tip } from "@/components/ui/tooltip";
import { CommandDialog, CommandEmpty, CommandFooter, CommandInput, CommandItem, CommandList } from "@/components/ui/command";
import { NARROW, useBackLayer, useMedia } from "@/lib/history";

// The session switcher: a rail on the left (collapsed to dots, expanded to
// titles; a mouse opens it by resting on it, a finger by tapping »; every
// target is target-touch, 44px, on a touch screen) and, through the keys in lib/switchkeys.js, a recently-used list
// (Alt+`) and a search overlay (Alt+K). Sessions come from lib/sessions.js.

const PIN_KEY = "stack.rail.pinned";
const readPinned = () => { try { return localStorage.getItem(PIN_KEY) === "1"; } catch { return false; } };
const savePinned = (on) => { try { localStorage.setItem(PIN_KEY, on ? "1" : "0"); } catch { /* storage blocked */ } };

const dotState = (s) => (s.waiting ? "waiting" : s.status || "idle");
const DOT = { waiting: "bg-warning", busy: "bg-brand", idle: "bg-line-strong" };

function byAgent(sessions) {
  const groups = new Map();
  for (const s of sessions) groups.set(s.agent, [...(groups.get(s.agent) || []), s]);
  return [...groups];
}

// A session of agent can be added to a standing team that lists the agent,
// or to a team a leader formed (phei takes any agent into a team without an
// agent list). One formed by agents without a leader is left out.
const offered = (team, agent) =>
  team.agents?.length ? team.agents.includes(agent) : (team.members || []).some((m) => m.role === "leader");

// termHref(session) -> "" or a link to the session in the terminal (shown expanded).
// teams (phei's team views), onAddToTeam(session, id), onLeaveTeam(session, id):
// a team session shows its team and can leave it; another session can be
// added to a team offered() for its agent.
export function SessionRail({ sessions, current, onPick, onAgent, termHref, teams = [], onAddToTeam, onLeaveTeam, teamError = "" }) {
  const [pinned, setPinned] = useState(readPinned);
  const [open, setOpen] = useState(pinned);
  const hover = useRef(0);
  const box = useRef(null);
  const expanded = open || pinned;
  // On a phone the open list lies over the conversation: Back closes it.
  const narrow = useMedia(NARROW);
  useBackLayer(open && !pinned && narrow, () => setOpen(false));

  useEffect(() => {
    if (!expanded || pinned) return undefined;
    const onKey = (e) => { if (e.key === "Escape") setOpen(false); };
    const onDown = (e) => { if (box.current && !box.current.contains(e.target)) setOpen(false); };
    window.addEventListener("keydown", onKey);
    document.addEventListener("mousedown", onDown);
    return () => { window.removeEventListener("keydown", onKey); document.removeEventListener("mousedown", onDown); };
  }, [expanded, pinned]);

  const pin = () => { savePinned(!pinned); setPinned(!pinned); setOpen(!pinned); };

  return (
    <nav ref={box} aria-label="Sessions"
      onPointerEnter={(e) => { if (e.pointerType !== "mouse") return; clearTimeout(hover.current); hover.current = setTimeout(() => setOpen(true), 300); }}
      onPointerLeave={(e) => { if (e.pointerType !== "mouse") return; clearTimeout(hover.current); if (!pinned) setOpen(false); }}
      className={`absolute inset-y-0 left-0 z-frame flex flex-col gap-2 overflow-y-auto bg-nav py-2 text-nav-fg transition-[width] duration-panel ${expanded ? "w-[260px] border-r border-nav-line px-2 shadow-lg" : "w-target-touch items-center shadow-[inset_-1px_0_0_var(--color-nav-line)]"}`}>
      {/* Collapsed, the rail is target-touch wide; its edge is an inset line, so a 44px target fits. */}
      {expanded ? (
        <button type="button" onClick={pin} className="flex min-h-control-h-sm items-center gap-1.5 self-end rounded-sm px-1.5 text-caption text-nav-fg hover:bg-nav-hover pointer-coarse:min-h-target-touch"
          aria-label={pinned ? "Unpin the session list" : "Keep the session list open"}>
          {pinned ? <PinOff className="size-3.5" aria-hidden /> : <Pin className="size-3.5" aria-hidden />}{pinned ? "Unpin" : "Pin"}
        </button>
      ) : (
        <button type="button" onClick={() => setOpen(true)} aria-label="Expand sessions" className="grid h-control-h-sm w-full shrink-0 place-items-center rounded-sm text-caption text-nav-fg hover:bg-nav-hover pointer-coarse:h-target-touch">»</button>
      )}
      <SessionList sessions={sessions} current={current} expanded={expanded} onPick={onPick} onAgent={onAgent} termHref={termHref}
        teams={teams} onAddToTeam={onAddToTeam} onLeaveTeam={onLeaveTeam} teamError={teamError} />
    </nav>
  );
}

// dotLabel: a session's title, step and state, for its dot.
const dotLabel = (s, st) => `${s.title}${s.step ? `, ${s.step}` : ""} (${st})`;

// SessionList: the running sessions grouped by agent, as dots (collapsed) or
// rows with titles, steps, terminal links and team actions (expanded). Used by
// the terminal's rail and by the main app's side navigation.
export function SessionList({ sessions, current, expanded, onPick, onAgent, termHref, teams = [], onAddToTeam, onLeaveTeam, teamError = "" }) {
  return (
    <>
      {expanded && teamError && <p role="alert" className="m-0 rounded-sm bg-warning px-1.5 py-0.5 text-caption text-surface">{teamError}</p>}
      {byAgent(sessions).map(([agent, list]) => (
        <div key={agent} className={`flex flex-col gap-1 ${expanded ? "" : "items-center"}`}>
          <Tip label={`${agent}'s whole terminal`} side="right">
          <button type="button" onClick={() => onAgent(agent)} aria-label={`Open ${agent}'s terminal`}
            className={`flex min-h-control-h-sm shrink-0 items-center gap-1.5 rounded-sm px-1 text-caption text-nav-fg hover:bg-nav-hover pointer-coarse:min-h-target-touch ${expanded ? "" : "w-full max-w-target-touch justify-center"}`}>
            <i className="size-2.5 shrink-0 rounded-[2px]" style={{ background: `var(--chart-${agentNumber(agent)})` }} />
            {expanded ? <><span className="font-medium" translate="no">{agent}</span><SquareTerminal className="ml-auto size-3.5" aria-hidden /></> : <span translate="no">{agentNumber(agent)}</span>}
          </button>
          </Tip>
          {list.map((s) => {
            const st = dotState(s);
            const here = s.key === current;
            const term = expanded && termHref ? termHref(s) : "";
            const row = (
              <button key={s.key} type="button" data-session={s.key} data-status={st} aria-current={here ? "true" : undefined}
                aria-label={expanded ? undefined : dotLabel(s, st)} onClick={() => onPick(s)}
                className={expanded
                  ? `flex min-h-control-h-sm w-full items-center gap-2 rounded-sm px-2 py-1 text-left text-caption pointer-coarse:min-h-target-touch ${here ? "bg-nav-hover text-nav-active" : "hover:bg-nav-hover"}`
                  : "group/dot grid size-6 shrink-0 place-items-center rounded-full pointer-coarse:size-target-touch"}>
                {/* Collapsed, the dot is drawn 24px (its ring marks the current session); the button around it is the target. */}
                {expanded
                  ? <i className={`size-2 shrink-0 rounded-full ${DOT[st] || DOT.idle}`} />
                  : <span className={`grid size-6 place-items-center rounded-full group-hover/dot:bg-nav-hover ${here ? "ring-2 ring-nav-active" : ""}`}><i className={`size-2 rounded-full ${DOT[st] || DOT.idle}`} /></span>}
                {expanded && (
                  <span className="flex min-w-0 flex-1 flex-col">
                    <span className="truncate">{s.title}</span>
                    {s.step && <span className="truncate text-nav-section">{s.step}</span>}
                  </span>
                )}
                {expanded && s.waiting && <span className="shrink-0 rounded-full bg-warning px-1.5 text-caption font-semibold text-surface">waiting</span>}
              </button>
            );
            // Collapsed, the dot names its session in a tip (and to screen readers).
            if (!expanded) return <Tip key={s.key} label={dotLabel(s, st)} side="right">{row}</Tip>;
            const inView = teams.find((v) => (v.team.members || []).some((m) => m.sessionId === `cc-${s.sessionId}`));
            const inTeam = inView?.team;
            const spawned = spawnedTask(inView, `cc-${s.sessionId}`);
            const offer = inTeam ? [] : teams.filter((v) => offered(v.team, s.agent)).map((v) => v.team);
            return (
              <div key={s.key} data-row className="flex flex-col gap-0.5">
                <div className="flex items-center gap-1">
                  <div className="min-w-0 flex-1">{row}</div>
                  {term && <Tip label="Open in the terminal"><a href={term} aria-label={`${s.title} in the terminal`}
                    className="grid size-control-h-sm shrink-0 place-items-center rounded-sm text-nav-fg hover:bg-nav-hover pointer-coarse:size-target-touch"><SquareTerminal className="size-3.5" aria-hidden /></a></Tip>}
                </div>
                {inTeam && onLeaveTeam && (
                  <div className="flex items-center gap-1.5 pl-6 text-caption text-nav-fg">
                    <span className="truncate">team {inTeam.name}{spawned ? `, spawned: ${spawned.title}` : ""}</span>
                    <button type="button" onClick={() => onLeaveTeam(s, inTeam.id)} aria-label={`Leave team ${inTeam.name}`}
                      className="min-h-target-min rounded-sm px-1 underline-offset-2 hover:underline pointer-coarse:min-h-target-touch">leave</button>
                  </div>
                )}
                {offer.length > 0 && onAddToTeam && (
                  <select aria-label={`Add ${s.title} to a team`} value="" onChange={(e) => e.target.value && onAddToTeam(s, e.target.value)}
                    className="ml-6 min-h-control-h-sm rounded-sm border border-nav-line bg-nav px-1 text-caption text-nav-fg pointer-coarse:min-h-target-touch">
                    <option value="">Add to team…</option>
                    {offer.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
                  </select>
                )}
              </div>
            );
          })}
        </div>
      ))}
    </>
  );
}

// Switcher draws the recently-used list and the search overlay; its key
// handler is handed out through keyTarget.current so the terminal can call
// it before xterm and the main app from a window listener.
export const FIND_SESSION = "marathon-find-session";

export function Switcher({ sessions, current, onPick, keyTarget }) {
  const [cycle, setCycle] = useState(null); // {list, index}
  const [search, setSearch] = useState(false);
  const live = useRef({ sessions, current, onPick, list: [] });
  live.current.sessions = sessions;
  live.current.current = current;
  live.current.onPick = onPick;

  const keys = useMemo(() => createSwitchKeys({
    cycleOpen: (index) => {
      const { sessions: all, current: here } = live.current;
      const mru = orderByMru(all, readMru());
      const list = [...mru.filter((s) => s.key === here), ...mru.filter((s) => s.key !== here)];
      live.current.list = list;
      // The list starts with the current session; without one, the most recent is first.
      const start = !list.some((s) => s.key === here) && index === 1 ? 0 : index;
      setCycle({ list, index: start });
      return start;
    },
    cycleMove: (index) => setCycle((c) => (c ? { ...c, index } : c)),
    cycleCommit: (index) => { const s = live.current.list[index]; setCycle(null); if (s) live.current.onPick(s); },
    cycleCancel: () => setCycle(null),
    search: () => setSearch(true),
    step: (delta) => {
      const { sessions: all, current: here } = live.current;
      if (!all.length) return;
      const at = all.findIndex((s) => s.key === here);
      live.current.onPick(all[(at + delta + all.length) % all.length]);
    },
  }, () => live.current.sessions.length), []);

  // The phone's top bar opens the finder with this event (it has no Alt+K).
  useEffect(() => {
    const open = () => setSearch(true);
    window.addEventListener(FIND_SESSION, open);
    return () => window.removeEventListener(FIND_SESSION, open);
  }, []);

  useEffect(() => {
    keyTarget.current = keys.handle;
    const onBlur = () => keys.blur();
    window.addEventListener("blur", onBlur);
    return () => { window.removeEventListener("blur", onBlur); if (keyTarget.current === keys.handle) keyTarget.current = null; };
  }, [keys, keyTarget]);

  return (
    <>
      {cycle && (
        <div className="fixed inset-0 z-overlay grid place-items-center bg-scrim">
          <ul role="listbox" aria-label="Recent sessions" className="m-0 flex w-[min(92vw,26rem)] list-none flex-col gap-0.5 rounded-lg border border-line bg-surface p-2 shadow-lg">
            {cycle.list.map((s, i) => (
              <li key={s.key} role="option" aria-selected={i === cycle.index}
                className={`flex items-center gap-2 rounded-md px-3 py-1.5 text-table ${i === cycle.index ? "bg-brand-soft text-brand" : "text-fg"}`}>
                <span className="text-caption text-muted" translate="no">{s.agent}</span><span className="min-w-0 flex-1 truncate">{s.title}</span>
              </li>
            ))}
          </ul>
        </div>
      )}
      {search && <SearchOverlay sessions={sessions} onPick={(s) => { setSearch(false); onPick(s); }} onClose={() => setSearch(false)} />}
    </>
  );
}

// SearchOverlay: the Alt+K finder as a CommandDialog: Tab stays inside, ↑/↓
// move the active row while focus stays in the field, Enter opens it, Escape
// or a click on the scrim closes it and focus goes back where it was.
function SearchOverlay({ sessions, onPick, onClose }) {
  const [q, setQ] = useState("");
  const words = q.toLowerCase().split(/\s+/).filter(Boolean);
  const hits = sessions.filter((s) => words.every((w) => `${s.agent} ${s.title}`.toLowerCase().includes(w)));
  return (
    <CommandDialog open onClose={onClose} label="Find a session" shouldFilter={false} loop>
      <CommandInput aria-label="Find a session" placeholder="Agent or title…" value={q} onValueChange={setQ} onCancel={onClose} />
      <CommandList aria-label="Running sessions">
        <CommandEmpty>No running session matches.</CommandEmpty>
        {hits.map((s) => (
          <CommandItem key={s.key} value={s.key} onSelect={() => onPick(s)}>
            <span className="text-caption text-muted" translate="no">{s.agent}</span><span className="min-w-0 flex-1 truncate">{s.title}</span>
            {s.waiting && <span className="text-caption text-warning">waiting</span>}
          </CommandItem>
        ))}
      </CommandList>
      <CommandFooter><span><kbd>↑</kbd> <kbd>↓</kbd> move</span><span><kbd>Enter</kbd> open</span><span><kbd>Esc</kbd> close</span></CommandFooter>
    </CommandDialog>
  );
}
