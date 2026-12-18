import { Command as CommandPrimitive } from "cmdk";
import { Search } from "lucide-react";
import { Dialog } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";

// Command as in shadcn/ui (cmdk), drawn per the dateo CommandPalette card. The
// input is a combobox that keeps focus while ↑/↓ move the active row
// (aria-activedescendant) and Enter opens it; the rows are a listbox.

export function Command({ className, ...props }) {
  return <CommandPrimitive className={cn("flex h-full min-h-0 flex-col bg-surface text-fg", className)} {...props} />;
}

// CommandDialog: the palette in a modal Dialog (focus trap, Escape, scrim;
// full screen on phones). label names the dialog and the input.
export function CommandDialog({ open, onClose, label, children, className, ...props }) {
  return (
    <Dialog open={open} onClose={onClose} variant="palette" aria-label={label}>
      <Command label={label} className={cn("max-h-[min(70vh,560px)] max-sm:max-h-none", className)} {...props}>{children}</Command>
    </Dialog>
  );
}

// CommandInput: row-h-touch tall with a search icon; its focus is a 2px focus
// line under the field. onCancel: the phones' Cancel button (no Esc key there).
export function CommandInput({ className, onCancel, ...props }) {
  return (
    <div className="flex shrink-0 items-center gap-2 border-b border-line pl-3 pr-safe-3 focus-within:shadow-[inset_0_-2px_0_var(--color-focus)] max-sm:pt-[env(safe-area-inset-top)]">
      <Search className="size-4 shrink-0 text-faint" aria-hidden />
      <CommandPrimitive.Input data-autofocus autoCapitalize="off" autoCorrect="off" spellCheck={false} enterKeyHint="go"
        className={cn("h-row-h-touch min-w-0 flex-1 border-0 bg-transparent text-body text-fg outline-none placeholder:text-faint", className)}
        {...props} />
      {onCancel && <button type="button" onClick={onCancel}
        className="min-h-target-touch shrink-0 cursor-pointer rounded-sm border-0 bg-transparent px-2 text-label text-brand sm:hidden">Cancel</button>}
    </div>
  );
}

export function CommandList({ className, ...props }) {
  return <CommandPrimitive.List className={cn("min-h-0 flex-1 overflow-y-auto overscroll-contain p-1.5", className)} {...props} />;
}

export function CommandEmpty({ className, ...props }) {
  return <CommandPrimitive.Empty className={cn("px-3 py-2 text-table text-muted", className)} {...props} />;
}

export function CommandGroup({ className, ...props }) {
  return (
    <CommandPrimitive.Group
      className={cn("[&_[cmdk-group-heading]]:px-3 [&_[cmdk-group-heading]]:pt-2 [&_[cmdk-group-heading]]:pb-1 [&_[cmdk-group-heading]]:text-caption [&_[cmdk-group-heading]]:font-semibold [&_[cmdk-group-heading]]:uppercase [&_[cmdk-group-heading]]:text-faint", className)}
      {...props} />
  );
}

// A row: hover on bg-hover, the active (keyboard) row on bg-selected.
export function CommandItem({ className, ...props }) {
  return (
    <CommandPrimitive.Item
      className={cn("flex min-h-row-h cursor-pointer items-center gap-2 rounded-md px-3 py-1.5 text-table text-fg hover:bg-hover data-[selected=true]:bg-selected pointer-coarse:min-h-row-h-touch", className)}
      {...props} />
  );
}

// The keys, on wider screens only (CommandPalette card: footer).
export function CommandFooter({ className, ...props }) {
  return <div className={cn("flex shrink-0 gap-4 border-t border-line bg-subtle px-3 py-1.5 text-caption text-muted max-sm:hidden [&_kbd]:font-mono", className)} {...props} />;
}
