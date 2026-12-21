import { useEffect, useRef, useState } from "react";
import { ClipboardCopy, ClipboardPaste, Keyboard, LogOut } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Tip } from "@/components/ui/tooltip";
import { LayerContext } from "@/components/ui/dialog";
import { useBackLayer } from "@/lib/history";
import { api } from "@/lib/api";

// JoinScreen: a session's browser or a VM over the whole window, to take part
// with mouse and keyboard. noVNC talks VNC to the broker over a WebSocket
// (broker join.go); noVNC is loaded on the first join only.
//
// The bridge has no clipboard, so Paste and Copy are buttons: Paste types the
// text (in a VM with the keyboard layout chosen for it here, kept per VM),
// Copy takes the text selected in the browser. Escape goes to the screen, so
// Leave is a button too.

const loadRFB = () => import("@novnc/novnc").then((m) => m.default);

export const layoutKey = (vm) => `marathon.join.layout.${vm}`;

// joinURL: the WebSocket for target ({vm, layout} or {agent, session}).
export function joinURL(target, loc = window.location) {
  const q = target.vm ? { vm: target.vm, layout: target.layout || "" } : { agent: target.agent, session: target.session };
  return `${loc.protocol === "https:" ? "wss:" : "ws:"}//${loc.host}/api/live/join?${new URLSearchParams(q)}`;
}

function useLayouts(on) {
  const [list, setList] = useState(null);
  useEffect(() => {
    if (!on) return undefined;
    let stop = false;
    api("/api/live/join/layouts").then((d) => !stop && setList(d)).catch(() => !stop && setList({ layouts: [], default: "" }));
    return () => { stop = true; };
  }, [on]);
  return list;
}

export function JoinScreen({ target, label, onLeave }) {
  const ref = useRef(null);
  const screen = useRef(null);
  const rfbRef = useRef(null);
  const isVM = !!target?.vm;
  const layouts = useLayouts(isVM);
  const [layout, setLayout] = useState(() => (isVM && localStorage.getItem(layoutKey(target.vm))) || "");
  const [state, setState] = useState("connecting"); // connecting | on | off
  const [why, setWhy] = useState("");
  const [note, setNote] = useState("");
  const [pasting, setPasting] = useState(null); // null, or the text being entered
  const [retry, setRetry] = useState(0);
  const shown = !!target;

  useBackLayer(shown, onLeave);
  useEffect(() => {
    const d = ref.current;
    if (d && shown && !d.open) d.showModal?.();
    if (d && !shown && d.open) d.close?.();
  }, [shown]);

  const effLayout = isVM ? layout || layouts?.default || "" : "";
  const url = shown && (!isVM || layouts) ? joinURL({ ...target, layout: effLayout }) : "";
  useEffect(() => {
    if (!url || !screen.current) return undefined;
    let rfb = null, stop = false;
    setState("connecting"); setWhy("");
    loadRFB().then((RFB) => {
      if (stop) return;
      rfb = new RFB(screen.current, url, { wsProtocols: ["binary"], shared: true });
      rfb.scaleViewport = true;
      rfb.focusOnClick = true;
      rfb.addEventListener("connect", () => { setState("on"); rfb.focus(); });
      rfb.addEventListener("disconnect", (e) => {
        setState("off");
        setWhy(e.detail?.clean ? "The screen closed the connection." : "The connection broke off.");
      });
      rfbRef.current = rfb;
    }).catch((e) => { setState("off"); setWhy(`The viewer did not load: ${e.message}`); });
    return () => { stop = true; rfbRef.current = null; try { rfb?.disconnect(); } catch { /* already gone */ } };
  }, [url, retry]);

  const pickLayout = (id) => {
    localStorage.setItem(layoutKey(target.vm), id);
    setLayout(id);
  };

  const sendPaste = async (text) => {
    setPasting(null);
    if (!text) return;
    setNote("Typing…");
    try {
      const body = isVM ? { vm: target.vm, layout: effLayout, text } : { agent: target.agent, session: target.session, text };
      const r = await api("/api/live/join/paste", body);
      setNote(r.skipped ? `Typed ${r.typed} characters; this layout has no key for: ${r.skipped}` : `Typed ${r.typed} characters.`);
    } catch (e) { setNote(`Paste failed: ${e.message}`); }
    rfbRef.current?.focus();
  };

  const paste = async () => {
    // Reading the clipboard needs the user's permission; without it, a field to paste into.
    try {
      const text = await navigator.clipboard.readText();
      if (text) { await sendPaste(text); return; }
    } catch { /* no permission or no clipboard API */ }
    setPasting("");
  };

  const copy = async () => {
    try {
      const { text } = await api(`/api/live/join/copy?${new URLSearchParams({ agent: target.agent, session: target.session })}`);
      if (!text) { setNote("Nothing is selected in the browser."); return; }
      await navigator.clipboard.writeText(text);
      setNote(`Copied ${text.length} characters.`);
    } catch (e) { setNote(`Copy failed: ${e.message}`); }
    rfbRef.current?.focus();
  };

  return (
    <dialog ref={ref} aria-label={`${label}, joined`} onCancel={(e) => e.preventDefault()}
      className="m-0 h-dvh max-h-none w-screen max-w-none border-0 bg-surface p-0 pt-safe-top text-fg backdrop:bg-[color-mix(in_srgb,var(--nav-bg)_70%,transparent)]">
      {shown && (
        <LayerContext value={ref.current}>
          <div className="flex h-full flex-col">
            <div className="flex flex-wrap items-center gap-1 border-b border-line px-3 py-1.5">
              <span className={`size-2 rounded-full ${state === "on" ? "bg-success" : state === "off" ? "bg-danger" : "bg-warning"}`} aria-hidden />
              <span className="min-w-0 flex-1 truncate text-caption text-muted">
                {label} · {state === "on" ? "joined: your mouse and keyboard go to it" : state === "off" ? why : "connecting…"}
              </span>
              {note && <span role="status" className="truncate text-caption text-faint">{note}</span>}
              {isVM && layouts?.layouts?.length > 0 && (
                <label className="inline-flex items-center gap-1 text-caption text-muted">
                  <Keyboard className="size-3.5" aria-hidden />
                  <span className="sr-only">Keyboard layout of the VM</span>
                  <select value={effLayout} onChange={(e) => pickLayout(e.target.value)} aria-label="Keyboard layout of the VM"
                    className="rounded-sm border border-line bg-surface px-1 py-0.5 text-caption text-fg">
                    {layouts.layouts.map((l) => <option key={l.id} value={l.id}>{l.name}</option>)}
                  </select>
                </label>
              )}
              {isVM && <Tip label="Send Ctrl+Alt+Del"><Button size="sm" variant="ghost" disabled={state !== "on"} onClick={() => rfbRef.current?.sendCtrlAltDel()}>Ctrl+Alt+Del</Button></Tip>}
              <Tip label={isVM ? "Type the clipboard on the VM's keyboard" : "Type the clipboard into the browser"}>
                <Button size="sm" variant="ghost" disabled={state !== "on"} onClick={paste}><ClipboardPaste />Paste</Button>
              </Tip>
              {!isVM && <Tip label="Copy the text selected in the browser"><Button size="sm" variant="ghost" disabled={state !== "on"} onClick={copy}><ClipboardCopy />Copy</Button></Tip>}
              {state === "off" && <Button size="sm" variant="default" onClick={() => { setNote(""); setRetry((n) => n + 1); }}>Reconnect</Button>}
              <Button size="sm" variant="primary" onClick={onLeave}><LogOut />Leave</Button>
            </div>
            {pasting !== null && (
              <form className="flex items-start gap-2 border-b border-line px-3 py-2" onSubmit={(e) => { e.preventDefault(); sendPaste(pasting); }}>
                <textarea autoFocus value={pasting} onChange={(e) => setPasting(e.target.value)} rows={3} aria-label="Text to type"
                  placeholder="Paste the text here (Ctrl+V), then Type it." className="min-w-0 flex-1 rounded-sm border border-line bg-surface p-2 text-data" />
                <Button type="submit" size="sm" variant="primary" disabled={!pasting}>Type it</Button>
                <Button type="button" size="sm" variant="ghost" onClick={() => setPasting(null)}>Cancel</Button>
              </form>
            )}
            <div ref={screen} data-testid="join-screen" className="min-h-0 flex-1 bg-nav" />
          </div>
        </LayerContext>
      )}
    </dialog>
  );
}
