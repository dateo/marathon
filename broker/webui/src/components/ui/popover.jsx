import { useContext } from "react";
import { Popover as PopoverPrimitive } from "radix-ui";
import { CircleHelp } from "lucide-react";
import { LayerContext } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";

// Popover as in shadcn/ui (Radix), drawn per the dateo Popover card: the pop
// surface (bg-surface, border, radius-md, shadow-md), space-3 padding, 320px
// (help: 280px), at most 70dvh, space-2 from its trigger, on the popover
// layer. Non-modal; a click outside or Escape closes it and focus goes back
// to the trigger. The help variant leaves focus on the trigger, which reads
// the text through aria-describedby (a toggletip, Mobile 4.2).
export const Popover = PopoverPrimitive.Root;
export const PopoverTrigger = PopoverPrimitive.Trigger;

export function PopoverContent({ className, variant = "default", sideOffset = 8, onOpenAutoFocus, ...props }) {
  const layer = useContext(LayerContext);
  return (
    <PopoverPrimitive.Portal container={layer || undefined}>
      <PopoverPrimitive.Content sideOffset={sideOffset} collisionPadding={8}
        onOpenAutoFocus={variant === "help" ? (e) => e.preventDefault() : onOpenAutoFocus}
        className={cn("z-popover flex max-h-[70dvh] max-w-[calc(100vw-2rem)] flex-col gap-3 overflow-y-auto overscroll-contain rounded-md border border-line bg-surface p-3 text-table text-fg shadow-md",
          variant === "help" ? "w-70" : "w-80", className)}
        {...props} />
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
