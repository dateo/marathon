import { useEffect, useId, useRef } from "react";
import { Button } from "@/components/ui/button";

// Confirmation for operations that cannot be undone (dateo Feedback): says what
// happens and what it ends; Cancel first and focused, the action named. The
// native <dialog> gives the focus trap, Escape and the backdrop without the
// injected <style> tags the CSP (style-src 'self') would block.
export function ConfirmDialog({ open, title, children, action, tone = "primary", onConfirm, onCancel }) {
  const ref = useRef(null);
  const cancelRef = useRef(null);
  const id = useId();
  useEffect(() => {
    const d = ref.current;
    if (!d) return;
    if (open && !d.open) { d.showModal(); cancelRef.current?.focus(); }
    if (!open && d.open) d.close();
  }, [open]);
  return (
    <dialog ref={ref} aria-labelledby={`${id}-t`} aria-describedby={`${id}-d`} onCancel={(e) => { e.preventDefault(); onCancel(); }}
      onClick={(e) => { if (e.target === ref.current) onCancel(); }}
      className="m-auto w-[min(480px,calc(100vw-32px))] rounded-lg border border-line bg-surface p-0 text-fg shadow-lg backdrop:bg-[color-mix(in_srgb,var(--nav-bg)_45%,transparent)]">
      {open && (
        <div className="flex flex-col gap-3 p-5">
          <h2 id={`${id}-t`} className="m-0 text-section text-balance">{title}</h2>
          <div id={`${id}-d`} className="text-table text-muted text-pretty">{children}</div>
          <div className="mt-2 flex flex-wrap justify-end gap-2">
            <Button ref={cancelRef} onClick={onCancel}>Cancel</Button>
            <Button variant={tone} onClick={onConfirm}>{action}</Button>
          </div>
        </div>
      )}
    </dialog>
  );
}
