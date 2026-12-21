import { useContext } from "react";
import { Tooltip as TooltipPrimitive } from "radix-ui";
import { LayerContext } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";

// Tooltip as in shadcn/ui (Radix), drawn per the dateo Tooltip card: the
// inverted ground (fg with surface text), caption type, at most 240px, 8px
// from its anchor, on the popover layer. It opens after 500ms on hover and at
// once on keyboard focus; Escape hides it. Never the only place for
// information: an icon button keeps its aria-label.
export function Tooltip({ delayDuration = 500, ...props }) {
  return (
    <TooltipPrimitive.Provider delayDuration={delayDuration}>
      <TooltipPrimitive.Root {...props} />
    </TooltipPrimitive.Provider>
  );
}

export const TooltipTrigger = TooltipPrimitive.Trigger;

export function TooltipContent({ className, sideOffset = 8, children, ...props }) {
  const layer = useContext(LayerContext);
  return (
    <TooltipPrimitive.Portal container={layer || undefined}>
      <TooltipPrimitive.Content sideOffset={sideOffset} collisionPadding={8}
        className={cn("z-popover max-w-60 rounded-sm bg-fg px-2 py-1 text-caption text-balance text-surface shadow-md", className)}
        {...props}>
        {children}
      </TooltipPrimitive.Content>
    </TooltipPrimitive.Portal>
  );
}

// Tip: the label of an icon-only control, instead of title="…". The child
// keeps its aria-label; the tip only shows it to sighted mouse and keyboard
// users. kbd: an optional key ("Esc").
export function Tip({ label, kbd, side, children }) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>{children}</TooltipTrigger>
      <TooltipContent side={side}>
        {label}{kbd && <kbd className="ml-1.5 font-mono opacity-75">{kbd}</kbd>}
      </TooltipContent>
    </Tooltip>
  );
}
