import { useEffect, useRef, useState } from "react";
import { Download, Globe, ImageOff, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Tip } from "@/components/ui/tooltip";
import { LayerContext } from "@/components/ui/dialog";
import { absFmt, rel } from "@/lib/format";
import { useBackLayer } from "@/lib/history";

// Pictures in a conversation: the screenshots tools return (Playwright, Chrome
// DevTools, qemu-mcp) and pictures pasted into a message. The relay lists them
// by reference; each one loads on its own from /api/chat/image, lazily, so a
// long conversation stays light. And the browser bar: what the session does in
// its browser right now, with the latest screenshot.

export const imageURL = (agent, session, ref) =>
  `/api/chat/image?${new URLSearchParams({ agent, session, ref })}`;

// Browser tools: Playwright MCP and Chrome DevTools MCP (shared or in the agent).
export const BROWSER_TOOL = /^mcp__(playwright|chrome-devtools[\w-]*)__/;
const CLOSES = /__(browser_close|close_page)$/;
export const BROWSER_RECENT_MS = 10 * 60 * 1000;

// Lightbox: the picture at full size in a native <dialog> (focus trap, Escape).
export function Lightbox({ src, alt, caption, onClose }) {
  const ref = useRef(null);
  useBackLayer(!!src, onClose); // Back closes it (Mobile 3.3)
  useEffect(() => {
    const d = ref.current;
    if (d && src && !d.open) d.showModal?.();
    if (d && !src && d.open) d.close?.();
  }, [src]);
  return (
    <dialog ref={ref} aria-label={alt} onCancel={(e) => { e.preventDefault(); onClose(); }}
      onClick={(e) => { if (e.target === ref.current) onClose(); }}
      className="m-auto max-h-[calc(100dvh-24px)] max-w-[calc(100vw-24px)] rounded-lg border border-line bg-surface p-0 text-fg shadow-lg backdrop:bg-scrim">
      {src && (
        <LayerContext value={ref.current}>
        <figure className="m-0 flex flex-col">
          <div className="flex items-center gap-2 border-b border-line px-3 py-1.5">
            <figcaption className="min-w-0 flex-1 truncate text-caption text-muted">{caption || alt}</figcaption>
            <Tip label="Download"><Button asChild size="icon" variant="ghost"><a href={src} download aria-label="Download"><Download /></a></Button></Tip>
            <Tip label="Close" kbd="Esc"><Button size="icon" variant="ghost" aria-label="Close" onClick={onClose}><X /></Button></Tip>
          </div>
          <img src={src} alt={alt} className="block max-h-[calc(100dvh-80px)] max-w-full object-contain" />
        </figure>
        </LayerContext>
      )}
    </dialog>
  );
}

// Thumb: one picture, small; a click shows it at full size.
function Thumb({ src, alt, caption, onOpen, className = "" }) {
  const [failed, setFailed] = useState(false);
  if (failed) {
    return (
      <span className={`flex h-24 w-36 items-center justify-center gap-1.5 rounded-md border border-line bg-subtle text-caption text-faint ${className}`}>
        <ImageOff className="size-4" aria-hidden />Not available
      </span>
    );
  }
  return (
    <button type="button" onClick={() => onOpen({ src, alt, caption })} title={caption || alt}
      className={`group block overflow-hidden rounded-md border border-line bg-subtle hover:border-line-strong ${className}`}>
      <img src={src} alt={alt} loading="lazy" decoding="async" onError={() => setFailed(true)}
        className="block h-full max-h-36 w-auto max-w-full object-contain transition-opacity group-hover:opacity-90 sm:max-h-44" />
    </button>
  );
}

// ChatImages: the pictures of a message or a run of steps, in a row that wraps.
export function ChatImages({ agent, session, images, label = "Screenshot" }) {
  const [open, setOpen] = useState(null);
  if (!images?.length) return null;
  return (
    <>
      <div className="flex flex-wrap gap-2" role="group" aria-label={images.length === 1 ? label : `${images.length} pictures`}>
        {images.map((img, i) => (
          <Thumb key={img.ref} src={imageURL(agent, session, img.ref)} onOpen={setOpen}
            alt={img.caption ? `${label}: ${img.caption}` : images.length > 1 ? `${label} ${i + 1}` : label}
            caption={img.caption} />
        ))}
      </div>
      <Lightbox src={open?.src} alt={open?.alt} caption={open?.caption} onClose={() => setOpen(null)} />
    </>
  );
}

// browserState: what the conversation's steps say about its browser: the page
// it is on, the latest screenshot, when it was last used, whether a browser
// step runs now or the browser was closed. null if it never used one.
export function browserState(entries) {
  const results = new Map();
  for (const e of entries) if (e.kind === "result") results.set(e.tool, e);
  let last = null, page = null, shot = null, steps = 0;
  for (const e of entries) {
    if (e.kind !== "tool" || !BROWSER_TOOL.test(e.name || "")) continue;
    steps++;
    last = e;
    const r = results.get(e.id);
    if (r?.page?.url) page = r.page;
    else if (/__(browser_navigate|navigate_page|new_page)$/.test(e.name)) {
      try { const u = JSON.parse(e.detail || "{}").url; if (u) page = { url: u, title: "" }; } catch { /* not JSON */ }
    }
    const img = r?.images?.[r.images.length - 1];
    if (img) shot = { ...img, ts: r.ts || e.ts, step: e.title };
  }
  if (!last) return null;
  return {
    page, shot, steps, step: last.title, ts: last.ts,
    running: !results.has(last.id),
    closed: CLOSES.test(last.name) && results.has(last.id),
    tool: (last.name.match(BROWSER_TOOL) || [])[1] || "browser",
  };
}

// BrowserBar: shown while the session uses a browser (a browser step runs, or
// one ran in the last ten minutes and the browser was not closed).
export function BrowserBar({ agent, session, state, live, now = Date.now() }) {
  const [open, setOpen] = useState(null);
  if (!state || state.closed || !live) return null;
  const age = state.ts ? now - new Date(state.ts).getTime() : 0;
  if (!state.running && age > BROWSER_RECENT_MS) return null;
  const src = state.shot ? imageURL(agent, session, state.shot.ref) : "";
  const name = state.tool === "playwright" ? "Playwright" : "Chrome DevTools";
  return (
    <section aria-label="Browser in use" className="flex items-center gap-3 border-b border-line bg-surface px-3 py-2 sm:px-6">
      <span className="relative flex size-8 shrink-0 items-center justify-center rounded-md bg-brand-soft text-brand">
        <Globe className="size-4" aria-hidden />
        {state.running && <span className="absolute -right-0.5 -top-0.5 size-2.5 rounded-full bg-success ring-2 ring-surface" aria-hidden />}
      </span>
      <div className="flex min-w-0 flex-1 flex-col">
        <span className="flex min-w-0 items-center gap-1.5 text-caption">
          <span className="shrink-0 whitespace-nowrap font-medium">{state.running ? `${name} at work` : `${name} open`}</span>
          <span className="min-w-0 truncate text-muted max-[480px]:hidden">{state.step}</span>
        </span>
        {state.page?.url
          ? <span className="min-w-0 truncate text-data text-faint" translate="no" title={state.page.title ? `${state.page.title} · ${state.page.url}` : state.page.url}>
              {state.page.title ? `${state.page.title} · ` : ""}{state.page.url}
            </span>
          : <span className="text-caption text-faint">No page yet</span>}
      </div>
      {src
        ? <button type="button" onClick={() => setOpen(src)} title={`Latest screenshot, ${rel(new Date(state.shot.ts))} ago`}
            aria-label={`Latest screenshot, ${rel(new Date(state.shot.ts))} ago`}
            className="h-12 w-20 shrink-0 overflow-hidden rounded-sm border border-line bg-subtle hover:border-line-strong">
            <img src={src} alt="" className="size-full object-cover object-top" />
          </button>
        : <span className="shrink-0 text-caption text-faint max-sm:hidden">No screenshot yet</span>}
      <Lightbox src={open} alt="Latest screenshot of the browser"
        caption={state.shot ? `${state.shot.step} · ${absFmt.format(new Date(state.shot.ts))}` : ""} onClose={() => setOpen(null)} />
    </section>
  );
}
