import { createContext, useContext, useState } from "react";
import { Popover as PopoverPrimitive } from "radix-ui";
import { CircleHelp, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, LayerContext } from "@/components/ui/dialog";
import { NARROW, useMedia } from "@/lib/history";
import { cn } from "@/lib/utils";

// Popover as in shadcn/ui (Radix), drawn per the dateo Popover card: the pop
// surface (bg-surface, border, radius-md, shadow-md), space-3 padding, 320px
// (help: 280px), at most 70dvh, space-2 from its trigger, on the popover
// layer. Non-modal; a click outside or Escape closes it and focus goes back
// to the trigger. The help variant leaves focus on the trigger, which reads
// the text through aria-describedby (a toggletip, Mobile 4.2).
//
// On phones (bp-phone) the content is a bottom sheet instead (Popover card,
// Mobile 5): a modal Dialog with a handle, the title (the content's
// aria-label) and Close in the header, and Close in the footer; the scrim,
// Esc and Back close it. The frame picks panel or sheet, never the caller.
const SheetContext = createContext(null);

export function Popover({ open: openProp, defaultOpen = false, onOpenChange, children, ...props }) {
  const [inner, setInner] = useState(defaultOpen);
  const open = openProp ?? inner;
  const set = (v) => { if (openProp === undefined) setInner(v); onOpenChange?.(v); };
  const narrow = useMedia(NARROW);
  return (
    <PopoverPrimitive.Root open={open} onOpenChange={set} {...props}>
      <SheetContext value={narrow ? { open, close: () => set(false) } : null}>{children}</SheetContext>
    </PopoverPrimitive.Root>
  );
}
export const PopoverTrigger = PopoverPrimitive.Trigger;

export function PopoverContent({ className, variant = "default", sideOffset = 8, onOpenAutoFocus, children, ...props }) {
  const layer = useContext(LayerContext);
  const sheet = useContext(SheetContext);
  if (sheet) {
    const label = props["aria-label"];
    return (
      <Dialog open={sheet.open} onClose={sheet.close} variant="sheet" aria-label={label} className="text-left font-normal">
        <div className="flex max-h-[90dvh] flex-col">
          <div className="mx-auto mt-2 h-1 w-10 shrink-0 rounded-full bg-line-strong" aria-hidden />
          <div className="flex shrink-0 items-center gap-2 pr-safe-2 pl-safe-4">
            <p className="m-0 min-w-0 flex-1 truncate text-label font-semibold">{label}</p>
            <Button variant="ghost" size="icon" aria-label="Close" onClick={sheet.close}><X /></Button>
          </div>
          <div className={cn("flex min-h-0 flex-col gap-3 overflow-y-auto overscroll-contain px-safe-4 pb-2 text-body text-fg", className)}>{children}</div>
          <div className="shrink-0 border-t border-line px-safe-4 pt-3 pb-safe">
            <Button className="w-full" onClick={sheet.close} data-autofocus>Close</Button>
          </div>
        </div>
      </Dialog>
    );
  }
  return (
    <PopoverPrimitive.Portal container={layer || undefined}>
      <PopoverPrimitive.Content sideOffset={sideOffset} collisionPadding={8}
        onOpenAutoFocus={variant === "help" ? (e) => e.preventDefault() : onOpenAutoFocus}
        className={cn("z-popover flex max-h-[70dvh] max-w-[calc(100vw-2rem)] flex-col gap-3 overflow-y-auto overscroll-contain rounded-md border border-line bg-surface p-3 text-table text-fg shadow-md",
          variant === "help" ? "w-70" : "w-80", className)}
        {...props}>{children}</PopoverPrimitive.Content>
    </PopoverPrimitive.Portal>
  );
}

export function PopoverTitle({ className, ...props }) {
  return <p className={cn("m-0 text-label font-semibold", className)} {...props} />;
}

// HelpPopover: the help button (circle-help, 16px, fg-subtle) after a label;
// label names what it explains ("About the cache column").
export function HelpPopover({ label, children, className }) {
  return (
    <Popover>
      <PopoverTrigger aria-label={label}
        className={cn("touch-hit inline-grid size-target-min shrink-0 cursor-pointer place-items-center rounded-sm border-0 bg-transparent p-0 align-middle text-faint hover:text-fg data-[state=open]:text-fg", className)}>
        <CircleHelp className="size-4" aria-hidden />
      </PopoverTrigger>
      <PopoverContent variant="help" aria-label={label}><p className="m-0 font-normal text-pretty">{children}</p></PopoverContent>
    </Popover>
  );
}
