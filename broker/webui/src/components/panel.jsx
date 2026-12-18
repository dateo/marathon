import { useEffect, useRef } from "react";
import { ChevronLeft, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Tip } from "@/components/ui/tooltip";
import { PaneResizer } from "@/components/resize";
import { useToastDock } from "@/components/common";
import { useDiscard, useTyped } from "@/components/discard";

// dateo SideSheet: docked to the right below the top bar, no scrim, the list
// stays usable; full screen below 900px, 560px up to 1400px, then 40% of the
// screen up to 960px, or as wide as its left edge was dragged. Focus moves to its title on open and when it shows another
// item; a title that is an element (new on every render) names the item by titleKey.
// Text typed in it and not sent yet makes Back, Close and Escape ask first
// (discard: the dialog's title and text); a button in the footer sends it.
export function SidePanel({ title, titleKey = title, head, onClose, children, foot, discard }) {
  const titleRef = useRef(null);
  const { typed, sent, props: typing } = useTyped(titleKey);
  const { close, release, dialog } = useDiscard(typed, onClose, discard);
  const toastDock = useToastDock(); // toasts sit above the footer's buttons, never over them
  // The page moves aside for the panel (index.css): both stay in view, side by side.
  useEffect(() => {
    const root = document.documentElement;
    root.dataset.sidePanel = String(Number(root.dataset.sidePanel || 0) + 1);
    return () => {
      const n = Number(root.dataset.sidePanel || 1) - 1;
      if (n > 0) root.dataset.sidePanel = String(n); else delete root.dataset.sidePanel;
    };
  }, []);
  useEffect(() => { titleRef.current?.focus(); }, [titleKey]);
  // iOS Safari lays the on-screen keyboard over the page (it ignores
  // interactive-widget=resizes-content): lift the panel above it, so the
  // footer's buttons stay reachable while a field is being typed in.
  const asideRef = useRef(null);
  useEffect(() => {
    const vv = window.visualViewport;
    if (!vv) return undefined;
    const fit = () => {
      const covered = Math.max(0, Math.round(window.innerHeight - vv.height - vv.offsetTop));
      if (!asideRef.current) return;
      asideRef.current.style.bottom = covered > 0 ? `${covered}px` : "";
      // Above the keyboard there is no home indicator to keep clear of.
      if (covered > 0) asideRef.current.dataset.keyboard = ""; else delete asideRef.current.dataset.keyboard;
    };
    vv.addEventListener("resize", fit);
    vv.addEventListener("scroll", fit);
    return () => { vv.removeEventListener("resize", fit); vv.removeEventListener("scroll", fit); };
  }, []);
  // Escape closes the panel, but not from a field with text in it: the answer
  // being typed stays (SideSheetStates), and not while a dialog or sheet
  // above the panel takes the key. Typed text elsewhere in it asks first.
  useEffect(() => {
    const onKey = (e) => {
      if (e.key !== "Escape" || e.defaultPrevented || document.querySelector("dialog[open]")) return;
      if (typedIn(e.target)) return;
      close();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [close]);
  // A button in the footer sends what was typed: nothing is left to discard.
  const onFootClick = (e) => { if (e.target.closest("button")) { release(); sent(); } };
  return (
    <aside ref={asideRef} aria-labelledby="panel-title"
      className="group/panel fixed right-0 left-(--nav-w) bottom-0 top-(--top-h) max-sm:top-0 z-sheet flex flex-col overscroll-contain border-l border-line bg-surface shadow-lg min-[900px]:left-auto min-[900px]:w-(--side-panel-w)">
      <PaneResizer label="Resize the panel" cssVar="--side-panel-w" storageKey="marathon.panel.width" className="max-[899px]:hidden" />
      {/* On phones the panel is a full-screen child page: it covers the top bar
          and starts with Back where the top bar has it (Mobile 3.1, 5). */}
      <div className="flex flex-col gap-2 border-b border-line pt-4 pr-safe-5 pb-4 pl-5 max-sm:pt-safe-top-2 max-sm:pl-safe-2">
        <div className="flex items-center justify-between gap-2">
          <Button variant="ghost" size="icon" aria-label="Back" onClick={close} className="shrink-0 sm:hidden"><ChevronLeft /></Button>
          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">{head}</div>
          <Tip label="Close" kbd="Esc"><Button variant="ghost" size="icon" aria-label="Close" onClick={close} className="max-sm:hidden"><X /></Button></Tip>
        </div>
        <h2 id="panel-title" ref={titleRef} tabIndex={-1} className="m-0 text-object break-words focus-visible:outline-none max-sm:pl-3">{title}</h2>
      </div>
      {/* The last block keeps clear of the home indicator and, in landscape, of
          the notch on the right (Mobile 4.5); left of the panel is the page. */}
      {dialog}
      <div {...typing} className={`flex flex-1 flex-col gap-4 overflow-auto pt-5 pr-safe-5 pl-5 ${foot ? "pb-5" : "pb-safe-5 group-data-keyboard/panel:pb-5"}`}>{children}</div>
      {foot && <div ref={toastDock} onClickCapture={onFootClick} className="relative flex flex-wrap items-center gap-2 border-t border-line bg-subtle pt-3 pr-safe-5 pb-safe pl-5 group-data-keyboard/panel:pb-3">{foot}</div>}
    </aside>
  );
}

// typedIn: a text field (or editable region) with text in it.
function typedIn(el) {
  if (!el || !(el instanceof Element)) return false;
  if (el.isContentEditable) return !!el.textContent.trim();
  if (el.matches("textarea, input:not([type=checkbox], [type=radio], [type=button], [type=submit], [type=reset], [type=range], [type=color], [type=file])")) return !!el.value.trim();
  return false;
}

export function Facts({ rows }) {
  return (
    <dl className="m-0 grid grid-cols-[minmax(110px,36%)_minmax(0,1fr)] gap-x-4 gap-y-2 text-table">
      {rows.filter(([, v]) => v).map(([k, v, mono]) => [
        <dt key={`k${k}`} className="text-muted">{k}</dt>,
        <dd key={`v${k}`} className={`m-0 min-w-0 break-words ${mono ? "text-data" : ""}`} translate={mono ? "no" : undefined}>{v}</dd>,
      ])}
    </dl>
  );
}
