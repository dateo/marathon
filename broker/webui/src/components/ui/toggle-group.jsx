import { ToggleGroup as ToggleGroupPrimitive } from "radix-ui";
import { cn } from "@/lib/utils";

// SegmentedControl: shadcn/ui's ToggleGroup (Radix, one choice), drawn per the
// dateo Tabs card: one border-strong frame, segments in label type divided by
// a hairline, the chosen one on brand-soft in brand. Tab enters the group at
// the chosen segment, ←/→ move, Space and Enter choose; it never ends with
// nothing chosen. size "sm" for panel headers.
export function SegmentedControl({ value, onValueChange, size = "md", className, children, ...props }) {
  return (
    <ToggleGroupPrimitive.Root type="single" value={value} onValueChange={(v) => { if (v) onValueChange(v); }}
      data-size={size}
      className={cn("group/seg inline-flex max-w-full shrink-0 overflow-hidden rounded-md border border-line-strong bg-surface", className)}
      {...props}>
      {children}
    </ToggleGroupPrimitive.Root>
  );
}

export function Segment({ className, ...props }) {
  return (
    <ToggleGroupPrimitive.Item
      className={cn(
        "inline-flex h-control-h cursor-pointer items-center justify-center gap-1.5 whitespace-nowrap border-0 border-l border-line bg-surface px-3 text-label text-muted first:border-l-0",
        "transition-colors hover:bg-hover hover:text-fg focus-visible:-outline-offset-2 group-data-[size=sm]/seg:h-control-h-sm pointer-coarse:h-target-touch group-data-[size=sm]/seg:pointer-coarse:h-target-touch",
        "data-[state=on]:bg-brand-soft data-[state=on]:text-brand disabled:cursor-not-allowed disabled:opacity-50 [&_svg]:size-4 [&_svg]:shrink-0",
        className)}
      {...props} />
  );
}
