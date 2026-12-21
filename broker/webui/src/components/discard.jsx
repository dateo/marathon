import { useCallback, useEffect, useRef, useState } from "react";
import { ConfirmDialog } from "@/components/ui/dialog";
import { leaveBack, useLeaveGuard } from "@/lib/history";

// useDiscard(unsent, onClose): Back or Close with a typed, unsent text asks
// "Discard …?" first (SideSheet: Esc leaves edit, asks before discarding).
// Keep editing (focused) leaves everything as it was, with the page's history
// entry back in place; Discard goes on where Back or Close was going.
// Returns close (for the Close and Back buttons and Escape), release (after
// the text is sent) and the dialog to render.
export function useDiscard(unsent, onClose, { title = "Discard what you typed?", text = "It has not been sent and is lost when you leave." } = {}) {
  const [asking, setAsking] = useState(null); // null, "back" (the browser's or phone's Back) or "close"
  const release = useLeaveGuard(unsent, () => setAsking((a) => a || "back"));
  const close = useCallback(() => (unsent ? setAsking("close") : onClose()), [unsent, onClose]);
  const discard = () => {
    const how = asking;
    release();
    setAsking(null);
    if (how === "back") leaveBack(); else onClose();
  };
  const dialog = (
    <ConfirmDialog open={!!asking} title={title} action="Discard" cancel="Keep editing" tone="danger"
      onConfirm={discard} onCancel={() => setAsking(null)}>
      {text}
    </ConfirmDialog>
  );
  return { close, release, dialog, asking: !!asking };
}

// useTyped(resetKey): whether a text field in a region holds text the user
// typed (changed since the field got focus). Spread props on the region;
// sent() forgets what was typed so far (after the answer went out).
export function useTyped(resetKey) {
  const start = useRef(new Map());
  const [typed, setTyped] = useState(false);
  useEffect(() => { start.current = new Map(); setTyped(false); }, [resetKey]);
  const check = useCallback(() => {
    setTyped([...start.current].some(([el, was]) => el.isConnected && textOf(el) && textOf(el) !== was));
  }, []);
  const sent = useCallback(() => {
    for (const el of start.current.keys()) start.current.set(el, textOf(el));
    setTyped(false);
  }, []);
  const props = {
    onFocus: (e) => { if (isTextField(e.target) && !start.current.has(e.target)) start.current.set(e.target, textOf(e.target)); },
    onInput: check,
  };
  return { typed, sent, props };
}

const TEXT = "textarea, input:not([type=checkbox], [type=radio], [type=button], [type=submit], [type=reset], [type=range], [type=color], [type=file], [type=hidden])";
function isTextField(el) {
  return el instanceof Element && (el.isContentEditable || el.matches(TEXT));
}
function textOf(el) {
  return (el.isContentEditable ? el.textContent : el.value || "").trim();
}
