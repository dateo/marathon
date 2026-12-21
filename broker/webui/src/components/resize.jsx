import { useEffect, useRef } from "react";

// A pane docked to the right gets wider when its left edge is dragged left.
// The width lives in a CSS variable on <html> (index.css has the default), so
// the page beside it follows (html[data-side-panel] #main) and the next pane
// of the same kind opens at the same width. Double-click goes back to the default.

const MIN = 360; // the pane, and what is left of the page
const STEP = 32;

export const clampWidth = (w, viewport) => Math.round(Math.min(Math.max(w, MIN), Math.max(MIN, viewport - MIN)));

const readWidth = (key) => {
  try { return Number(localStorage.getItem(key)) || 0; } catch { return 0; }
};
const saveWidth = (key, w) => {
  try { if (w) localStorage.setItem(key, String(w)); else localStorage.removeItem(key); } catch { /* storage blocked */ }
};

export const storedWidth = readWidth;

// The live pane beside a chat or terminal: its resizer and its width button.
export const PANE_WIDTH = { cssVar: "--live-pane-w", storageKey: "marathon.chat.pane.width" };

// setPaneWidth: the pane at width w (clamped, and kept for the next pane), or
// back at its default with 0. For a button that sets a width without a drag.
export function setPaneWidth(cssVar, storageKey, w) {
  const root = document.documentElement;
  const c = w ? clampWidth(w, window.innerWidth) : 0;
  if (c) root.style.setProperty(cssVar, `${c}px`); else root.style.removeProperty(cssVar);
  saveWidth(storageKey, c);
  return c;
}

export function PaneResizer({ label, cssVar, storageKey, className = "" }) {
  const ref = useRef(null);
  const root = document.documentElement;
  const apply = (w) => {
    if (w) root.style.setProperty(cssVar, `${w}px`); else root.style.removeProperty(cssVar);
  };
  useEffect(() => {
    const w = readWidth(storageKey);
    if (w) apply(clampWidth(w, window.innerWidth));
  }, [storageKey, cssVar]); // eslint-disable-line react-hooks/exhaustive-deps

  const current = () => readWidth(storageKey) || ref.current?.parentElement?.getBoundingClientRect().width || 0;
  const set = (w) => { const c = clampWidth(w, window.innerWidth); apply(c); saveWidth(storageKey, c); return c; };

  const onPointerDown = (e) => {
    if (e.button !== 0) return;
    e.preventDefault();
    const el = e.currentTarget, startX = e.clientX, startW = current();
    el.setPointerCapture?.(e.pointerId); // iframes and terminals under the pointer do not take the drag
    const move = (ev) => apply(clampWidth(startW + startX - ev.clientX, window.innerWidth));
    const up = (ev) => {
      el.removeEventListener("pointermove", move);
      el.removeEventListener("pointerup", up);
      el.removeEventListener("pointercancel", up);
      set(startW + startX - ev.clientX);
    };
    el.addEventListener("pointermove", move);
    el.addEventListener("pointerup", up);
    el.addEventListener("pointercancel", up);
  };
  const onKeyDown = (e) => {
    if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
    e.preventDefault();
    set(current() + (e.key === "ArrowLeft" ? STEP : -STEP));
  };
  const onDoubleClick = () => { apply(0); saveWidth(storageKey, 0); };

  return (
    <div ref={ref} role="separator" aria-orientation="vertical" aria-label={label} title={`${label} (double-click: default width)`} tabIndex={0}
      onPointerDown={onPointerDown} onKeyDown={onKeyDown} onDoubleClick={onDoubleClick}
      className={`absolute inset-y-0 -left-1 z-sticky w-2 cursor-col-resize touch-none select-none hover:bg-brand/30 focus-visible:bg-brand/40 focus-visible:outline-none ${className}`}>
      {/* The grip shows that the edge can be dragged. */}
      <span aria-hidden className="pointer-events-none absolute top-1/2 left-1/2 h-10 w-1 -translate-x-1/2 -translate-y-1/2 rounded-full bg-line-strong" />
    </div>
  );
}
