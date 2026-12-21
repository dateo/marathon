import { useEffect, useRef, useState } from "react";
import { Code, Image, Maximize2, Minus, Plus, X } from "lucide-react";
import { CodeBlock } from "@/components/code";
import { Button } from "@/components/ui/button";
import { Tip } from "@/components/ui/tooltip";
import { LayerContext } from "@/components/ui/dialog";
import { useBackLayer } from "@/lib/history";

// A ```mermaid fence as a diagram. Mermaid is loaded on the first diagram, so
// pages without one never fetch it. Its SVG carries a <style> element, which
// the web UI's CSP refuses inline; as an <img> from a data: URL the SVG is a
// document of its own and keeps its styles. Labels are SVG text, not HTML
// (htmlLabels off), as an image does not render HTML inside SVG everywhere.
// A diagram that does not parse shows as code with the reason; Mermaid's own
// "Syntax error" picture is suppressed, as Mermaid would leave it in a
// temporary element on <body>, below the app.

let loading = null;
let queue = Promise.resolve();
let seq = 0;

const load = () => (loading ||= import("mermaid").then((m) => m.default));

// renderMermaid: the SVG for code, one render at a time (Mermaid keeps global state).
export function renderMermaid(code, dark) {
  const run = queue.then(async () => {
    const mermaid = await load();
    mermaid.initialize({
      startOnLoad: false, suppressErrorRendering: true, securityLevel: "strict", theme: dark ? "dark" : "neutral",
      htmlLabels: false, flowchart: { htmlLabels: false }, fontFamily: '"IBM Plex Sans", ui-sans-serif, system-ui, sans-serif',
    });
    const { svg } = await mermaid.render(`mermaid-${++seq}`, code);
    return sized(svg);
  });
  queue = run.catch(() => {});
  return run;
}

// sized: an SVG of width="100%" has no size of its own as an image; its
// viewBox gives it one, and the image then scales down to fit.
export function sized(svg) {
  const vb = /viewBox="[-\d.]+ [-\d.]+ ([\d.]+) ([\d.]+)"/.exec(svg);
  if (!vb) return svg;
  return svg.replace(/<svg([^>]*?)\swidth="[^"]*"/, "<svg$1").replace(/<svg([^>]*?)\sheight="[^"]*"/, "<svg$1")
    .replace("<svg", `<svg width="${Math.ceil(+vb[1])}" height="${Math.ceil(+vb[2])}"`);
}

const MIN = 0.1, MAX = 8;
const clamp = (z) => Math.min(MAX, Math.max(MIN, z));

// DiagramViewer: a diagram over the whole window in a native <dialog> (focus
// trap, Escape), to zoom and pan. It opens fitted to the window. Buttons, + and
// - and 0, Ctrl or a pinch on the wheel or trackpad, and two fingers zoom;
// dragging or scrolling pans. It also shows a live picture (a VM's screen):
// src may change while it is open, and the zoom stays as it is. actions are
// more buttons for its bar (Join, for a live screen).
export function DiagramViewer({ src, onClose, label = "Diagram", actions = null }) {
  const ref = useRef(null);
  const box = useRef(null);
  const [nat, setNat] = useState(null);
  const [zoom, setZoomState] = useState(1);
  const zoomRef = useRef(1);
  const setZoom = (z) => { zoomRef.current = z; setZoomState(z); };
  const touches = useRef(new Map());
  const pinch = useRef(null);
  const drag = useRef(null);
  const fitted = useRef(false); // fitted to the window once, on the first picture

  useBackLayer(!!src, onClose); // Back closes it (Mobile 3.3)
  useEffect(() => {
    const d = ref.current;
    if (d && src && !d.open) d.showModal?.();
    if (d && !src && d.open) d.close?.();
    if (!src) { setNat(null); fitted.current = false; }
  }, [src]);

  const fit = (n = nat) => {
    const b = box.current;
    if (!b || !n) return 1;
    return clamp(Math.min((b.clientWidth - 32) / n.w, (b.clientHeight - 32) / n.h));
  };

  // zoomAt: zoom to z, keeping the point (x, y) of the viewport where it is.
  const zoomAt = (z, x, y) => {
    const b = box.current;
    z = clamp(z);
    if (!b) { setZoom(z); return; }
    const r = b.getBoundingClientRect();
    const px = x ?? r.width / 2, py = y ?? r.height / 2;
    const k = z / zoomRef.current;
    const left = (b.scrollLeft + px) * k - px, top = (b.scrollTop + py) * k - py;
    setZoom(z);
    requestAnimationFrame(() => { b.scrollLeft = left; b.scrollTop = top; });
  };

  // Ctrl+wheel (and a trackpad pinch) zooms; React's onWheel is passive, so
  // preventDefault needs a listener of our own.
  useEffect(() => {
    const b = box.current;
    if (!b || !src) return;
    const onWheel = (e) => {
      if (!e.ctrlKey && !e.metaKey) return;
      e.preventDefault();
      const r = b.getBoundingClientRect();
      zoomAt(zoomRef.current * Math.exp(-e.deltaY / 200), e.clientX - r.left, e.clientY - r.top);
    };
    b.addEventListener("wheel", onWheel, { passive: false });
    return () => b.removeEventListener("wheel", onWheel);
  }, [src]);

  const onKey = (e) => {
    if (e.key === "+" || e.key === "=") { e.preventDefault(); zoomAt(zoom * 1.25); }
    else if (e.key === "-") { e.preventDefault(); zoomAt(zoom / 1.25); }
    else if (e.key === "0") { e.preventDefault(); setZoom(fit()); }
  };

  const onPointerDown = (e) => {
    const b = box.current;
    b.setPointerCapture?.(e.pointerId);
    touches.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (touches.current.size === 2) {
      const [a, c] = [...touches.current.values()];
      pinch.current = { d: Math.hypot(a.x - c.x, a.y - c.y) || 1, z: zoomRef.current };
      drag.current = null;
    } else if (touches.current.size === 1) {
      drag.current = { x: e.clientX, y: e.clientY, l: b.scrollLeft, t: b.scrollTop };
    }
  };
  const onPointerMove = (e) => {
    if (!touches.current.has(e.pointerId)) return;
    touches.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
    const b = box.current;
    if (pinch.current && touches.current.size === 2) {
      const [a, c] = [...touches.current.values()];
      const r = b.getBoundingClientRect();
      zoomAt(pinch.current.z * Math.hypot(a.x - c.x, a.y - c.y) / pinch.current.d, (a.x + c.x) / 2 - r.left, (a.y + c.y) / 2 - r.top);
    } else if (drag.current) {
      b.scrollLeft = drag.current.l - (e.clientX - drag.current.x);
      b.scrollTop = drag.current.t - (e.clientY - drag.current.y);
    }
  };
  const onPointerUp = (e) => {
    touches.current.delete(e.pointerId);
    if (touches.current.size < 2) pinch.current = null;
    if (touches.current.size === 0) drag.current = null;
  };

  return (
    <dialog ref={ref} aria-label={label} onCancel={(e) => { e.preventDefault(); onClose(); }} onKeyDown={onKey}
      className="m-0 h-dvh max-h-none w-screen max-w-none border-0 bg-surface p-0 pt-safe-top text-fg backdrop:bg-[color-mix(in_srgb,var(--nav-bg)_70%,transparent)]">
      {src && (
        <LayerContext value={ref.current}>
        <div className="flex h-full flex-col">
          <div className="flex items-center gap-1 border-b border-line px-3 py-1.5">
            <span className="min-w-0 flex-1 truncate text-caption text-muted">{label}</span>
            <Tip label="Zoom out" kbd="-"><Button size="icon" variant="ghost" aria-label="Zoom out" onClick={() => zoomAt(zoom / 1.25)}><Minus /></Button></Tip>
            <Tip label="Actual size"><button type="button" onClick={() => zoomAt(1)} aria-label="Actual size"
              className="w-14 rounded-sm text-center text-caption tabular-nums text-muted hover:text-fg">{Math.round(zoom * 100)}%</button></Tip>
            <Tip label="Zoom in" kbd="+"><Button size="icon" variant="ghost" aria-label="Zoom in" onClick={() => zoomAt(zoom * 1.25)}><Plus /></Button></Tip>
            <Tip label="Fit to window" kbd="0"><Button size="icon" variant="ghost" aria-label="Fit to window" onClick={() => setZoom(fit())}><Maximize2 /></Button></Tip>
            {actions}
            <Tip label="Close" kbd="Esc"><Button size="icon" variant="ghost" aria-label="Close" onClick={onClose}><X /></Button></Tip>
          </div>
          <div ref={box} onPointerDown={onPointerDown} onPointerMove={onPointerMove} onPointerUp={onPointerUp} onPointerCancel={onPointerUp}
            className="min-h-0 flex-1 cursor-grab touch-none overflow-auto select-none active:cursor-grabbing">
            <div className="flex min-h-full min-w-full w-max items-center justify-center p-4">
              <img src={src} alt={label} draggable={false}
                onLoad={(e) => {
                  const n = { w: e.currentTarget.naturalWidth || 1, h: e.currentTarget.naturalHeight || 1 };
                  setNat(n);
                  if (!fitted.current) { fitted.current = true; setZoom(fit(n)); }
                }}
                style={nat ? { width: nat.w * zoom, height: nat.h * zoom } : undefined}
                className="block max-w-none" />
            </div>
          </div>
        </div>
        </LayerContext>
      )}
    </dialog>
  );
}

const isDark = () => document.documentElement.dataset.theme === "dark";

export function MermaidBlock({ code }) {
  const [dark, setDark] = useState(isDark);
  const [out, setOut] = useState({ svg: "", error: "" });
  const [source, setSource] = useState(false);
  const [full, setFull] = useState(false);
  useEffect(() => {
    const mo = new MutationObserver(() => setDark(isDark()));
    mo.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
    return () => mo.disconnect();
  }, []);
  useEffect(() => {
    let stop = false;
    renderMermaid(code, dark)
      .then((svg) => { if (!stop) setOut({ svg, error: "" }); })
      .catch((e) => { if (!stop) setOut({ svg: "", error: String(e?.message || e).split("\n")[0] }); });
    return () => { stop = true; };
  }, [code, dark]);

  if (out.error) {
    return (
      <div className="flex min-w-0 flex-col gap-1">
        <CodeBlock code={code} lang="mermaid" />
        <p className="m-0 text-caption text-faint">The diagram could not be drawn: {out.error}</p>
      </div>
    );
  }
  if (source || !out.svg) {
    return (
      <div className="flex min-w-0 flex-col gap-1">
        <CodeBlock code={code} lang="mermaid" />
        {out.svg
          ? <button type="button" onClick={() => setSource(false)} className="inline-flex w-fit items-center gap-1 rounded-sm px-1 text-caption text-muted hover:text-fg"><Image className="size-3.5" aria-hidden />Show the diagram</button>
          : <p className="m-0 text-caption text-faint" role="status">Drawing the diagram…</p>}
      </div>
    );
  }
  const src = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(out.svg)}`;
  const link = "inline-flex items-center gap-1 rounded-sm px-1 text-caption text-muted hover:text-fg";
  return (
    <figure className="m-0 flex min-w-0 flex-col gap-1">
      <button type="button" onClick={() => setFull(true)} title="Open full screen to zoom"
        className="block cursor-zoom-in overflow-x-auto rounded-md border border-line bg-surface p-3 hover:border-line-strong">
        <img src={src} alt="Diagram" className="mx-auto block h-auto max-w-full" />
      </button>
      <figcaption className="flex flex-wrap gap-2">
        <button type="button" onClick={() => setFull(true)} className={link}><Maximize2 className="size-3.5" aria-hidden />Full screen</button>
        <button type="button" onClick={() => setSource(true)} className={link}><Code className="size-3.5" aria-hidden />Show the source</button>
      </figcaption>
      <DiagramViewer src={full ? src : null} onClose={() => setFull(false)} />
    </figure>
  );
}
