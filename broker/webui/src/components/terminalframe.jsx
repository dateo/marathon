import { useEffect, useRef, useState } from "react";
import { agentName, isLocalAgent } from "@/lib/agentlooks";
import { termLink, terminalFrame } from "@/lib/format";
import { replaceHash } from "@/lib/history";

// TerminalFrame: an agent's tmux on #/terminal/<agent>, beside the navigation.
// The terminal is its own document (/terminal.html, the one page whose CSP
// allows the inline styles xterm.js draws with), framed here. The frame says
// which tmux window it shows (a "marathon-terminal" message); the address
// follows with replaceState, so the frame keeps its connection while you move
// between windows, and a reload or a shared link opens the same window.
// at changes with every new address (the route object). The frame loads once;
// a later address goes to it as a "marathon-terminal-go" message, so it also
// returns to a window it has moved away from inside tmux.
export function TerminalFrame({ agent, pane, back, mode, at, onShown }) {
  const frame = useRef(null);
  const [src] = useState(() => terminalFrame(agent, pane, back, mode));
  const first = useRef(true);
  useEffect(() => {
    if (first.current) { first.current = false; return; }
    frame.current?.contentWindow?.postMessage({ type: "marathon-terminal-go", agent, pane }, location.origin);
  }, [agent, pane, at]);
  useEffect(() => {
    // A local-model agent has no terminal: back to where the link came from.
    if (isLocalAgent(agent)) replaceHash(back.startsWith("#") ? back : "#/agents");
  }, [agent, back]);
  useEffect(() => {
    const on = (e) => {
      if (e.origin !== location.origin || e.source !== frame.current?.contentWindow || e.data?.type !== "marathon-terminal") return;
      const { agent: a, pane: p } = e.data;
      if (typeof a !== "string" || typeof p !== "string") return;
      history.replaceState(history.state, "", termLink(a, p, back, mode));
      onShown?.({ agent: a, pane: p });
    };
    window.addEventListener("message", on);
    return () => window.removeEventListener("message", on);
  }, [back, mode, onShown]);
  useEffect(() => () => onShown?.(null), [onShown]);
  if (isLocalAgent(agent)) return null;
  return (
    <>
    <h1 className="sr-only">Terminal of {agentName(agent)}</h1>
    <iframe ref={frame} src={src} title={`Terminal of ${agent}`}
      className="block h-[calc(100dvh-var(--top-h))] w-full border-0 bg-nav" allow="clipboard-read; clipboard-write" />
    </>
  );
}
