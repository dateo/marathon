import { createContext, useEffect, useId, useRef, useState } from "react";
import { cva } from "class-variance-authority";
import { Button } from "@/components/ui/button";
import { useBackLayer } from "@/lib/history";
import { cn } from "@/lib/utils";

// Dialog with shadcn/ui's parts (Dialog, DialogHeader, DialogTitle,
// DialogDescription, DialogFooter), drawn per the dateo Dialog card, on the
// native <dialog>: showModal() gives the focus trap, Escape, the scrim
// (::backdrop) and the top layer, and returns focus to the opener on close.
// Radix's Dialog would lock scrolling with an injected <style> tag, which the
// broker's CSP (style-src 'self', web.go) blocks.
//
// LayerContext names the open dialog, so a Tooltip or Popover inside it
// renders into the dialog (the top layer) instead of under it.
export const LayerContext = createContext(null);

const dialogVariants = cva("border border-line bg-surface p-0 text-fg shadow-lg backdrop:bg-scrim", {
  variants: {
    variant: {
      // Centred; on phones bottom-aligned above the home indicator (Mobile 5).
      default: "m-auto w-[min(480px,calc(100vw-2rem))] rounded-lg max-sm:mb-safe-4 max-sm:mt-auto",
      // The CommandPalette: near the top; full screen on phones.
      palette: "mx-auto mt-[12vh] mb-auto max-h-[min(70vh,560px)] w-[min(640px,calc(100vw-2rem))] overflow-hidden rounded-lg " +
        "max-sm:m-0 max-sm:h-dvh max-sm:max-h-none max-sm:w-full max-sm:max-w-none max-sm:rounded-none max-sm:border-0",
      // A bottom sheet (Mobile 5: a Popover on phones, the More sheet): full
      // width at the bottom, at most 90dvh, above the home indicator.
      sheet: "mx-0 mt-auto mb-0 max-h-[90dvh] w-full max-w-none overflow-hidden rounded-t-lg border-x-0 border-b-0",
    },
  },
  defaultVariants: { variant: "default" },
});

// open: shown or not; onClose: Escape, a click on the scrim, or the caller's
// own Cancel. initialFocus: a ref to focus once open, else an element marked
// data-autofocus, else the browser's first focusable element. The children
// mount only while open. Focus goes back to the opener on close, also when
// the caller unmounts the open dialog (the browser restores it only on close()).
// An open dialog is a history entry: Back closes it (Mobile 3.3).
export function Dialog({ open, onClose, initialFocus, variant, className, children, ...props }) {
  const [node, setNode] = useState(null);
  const opener = useRef(null);
  useBackLayer(open, onClose);
  useEffect(() => {
    if (!node) return undefined;
    if (open && !node.open) {
      opener.current = document.activeElement;
      node.showModal?.();
      (initialFocus?.current || node.querySelector("[data-autofocus]"))?.focus();
    }
    if (!open && node.open) node.close?.();
    if (!open) return undefined;
    return () => {
      const back = opener.current;
      opener.current = null;
      if (back?.isConnected && back !== document.body) back.focus?.();
    };
  }, [open, node, initialFocus]);
  return (
    <dialog ref={setNode} onCancel={(e) => { e.preventDefault(); onClose(); }}
      onClick={(e) => { if (e.target === node) onClose(); }}
      className={cn(dialogVariants({ variant }), className)} {...props}>
      {open && <LayerContext value={node}>{children}</LayerContext>}
    </dialog>
  );
}

export function DialogHeader({ className, ...props }) {
  return <div className={cn("flex flex-col gap-1", className)} {...props} />;
}
export function DialogTitle({ className, ...props }) {
  return <h2 className={cn("m-0 text-section text-balance", className)} {...props} />;
}
export function DialogDescription({ className, ...props }) {
  return <div className={cn("text-body text-muted text-pretty", className)} {...props} />;
}
// Actions: the safe one first. Right-aligned in a row; on phones stacked full
// width with the action at the bottom, in the thumb zone (Dialog card).
export function DialogFooter({ className, ...props }) {
  return <div className={cn("mt-2 flex flex-col gap-2 sm:flex-row sm:justify-end max-sm:*:w-full", className)} {...props} />;
}

// ConfirmDialog (shadcn's AlertDialog) for operations that cannot be undone
// (dateo Feedback): says what happens and what it ends; Cancel first and
// focused, the action named. cancel: the safe choice's own words ("Keep editing").
export function ConfirmDialog({ open, title, children, action, cancel = "Cancel", tone = "primary", onConfirm, onCancel }) {
  const cancelRef = useRef(null);
  const id = useId();
  return (
    <Dialog open={open} onClose={onCancel} initialFocus={cancelRef} role="alertdialog" aria-labelledby={`${id}-t`} aria-describedby={`${id}-d`}>
      <div className="flex flex-col gap-3 p-5">
        <DialogTitle id={`${id}-t`}>{title}</DialogTitle>
        <DialogDescription id={`${id}-d`}>{children}</DialogDescription>
        <DialogFooter>
          <Button ref={cancelRef} onClick={onCancel}>{cancel}</Button>
          <Button variant={tone} onClick={onConfirm}>{action}</Button>
        </DialogFooter>
      </div>
    </Dialog>
  );
}
export { ConfirmDialog as AlertDialog };
