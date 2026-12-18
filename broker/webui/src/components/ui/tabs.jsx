import { Tabs as TabsPrimitive } from "radix-ui";
import { cn } from "@/lib/utils";

// Tabs as in shadcn/ui (Radix), drawn per the dateo Tabs card: label type in
// fg-muted, the current tab in fg at 600 on a 2px brand underline, 40px row
// (target-touch on a touch screen), space-4 apart on a hairline. One tab stop:
// ←/→ move and show, Home/End jump. The row scrolls sideways, never wraps.
export function Tabs({ className, ...props }) {
  return <TabsPrimitive.Root className={cn("flex flex-col gap-3", className)} {...props} />;
}

export function TabsList({ className, ...props }) {
  return (
    <TabsPrimitive.List
      className={cn("flex min-w-0 gap-4 overflow-x-auto shadow-[inset_0_-1px_0_var(--color-line)] [scrollbar-width:none]", className)}
      {...props} />
  );
}

export function TabsTrigger({ className, ...props }) {
  return (
    <TabsPrimitive.Trigger
      className={cn(
        "inline-flex min-h-10 shrink-0 cursor-pointer items-center gap-1.5 whitespace-nowrap border-b-2 border-transparent bg-transparent px-0.5 text-label text-muted",
        "transition-colors hover:text-fg focus-visible:-outline-offset-2 pointer-coarse:min-h-target-touch [&_svg]:size-4 [&_svg]:shrink-0",
        "data-[state=active]:border-brand data-[state=active]:font-semibold data-[state=active]:text-fg disabled:cursor-not-allowed disabled:text-faint",
        className)}
      {...props} />
  );
}

export function TabsContent({ className, ...props }) {
  return <TabsPrimitive.Content className={cn("min-w-0", className)} {...props} />;
}

// TabCount: a tab's count as a caption pill (Tabs card).
export function TabCount({ className, ...props }) {
  return <span className={cn("rounded-full bg-subtle px-1.5 text-caption font-normal text-muted", className)} {...props} />;
}
