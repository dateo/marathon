import { cva } from "class-variance-authority";
import { Slot } from "radix-ui";
import { cn } from "@/lib/utils";

// dateo Button on shadcn/ui's anatomy: one primary per region, default
// (secondary) for the rest, ghost for quiet actions.
const buttonVariants = cva(
  "inline-flex items-center justify-center gap-1.5 whitespace-nowrap rounded-md border text-label " +
    "transition-colors duration-in ease-ui disabled:cursor-not-allowed disabled:opacity-50 " +
    "[&_svg]:size-4 [&_svg]:shrink-0 cursor-pointer touch-manipulation",
  {
    variants: {
      variant: {
        default: "border-line-strong bg-surface text-fg hover:bg-hover",
        primary: "border-brand bg-brand text-brand-ink hover:border-brand-hover hover:bg-brand-hover",
        ghost: "border-transparent bg-transparent text-muted hover:bg-hover hover:text-fg",
        danger: "border-danger bg-surface text-danger hover:bg-danger-soft",
      },
      size: {
        default: "h-8 px-3 pointer-coarse:min-h-target-touch",
        sm: "h-7 px-2.5 pointer-coarse:min-h-target-touch",
        icon: "size-8 pointer-coarse:size-target-touch",
      },
    },
    defaultVariants: { variant: "default", size: "default" },
  },
);

export function Button({ className, variant, size, asChild = false, ...props }) {
  const Comp = asChild ? Slot.Root : "button";
  return <Comp className={cn(buttonVariants({ variant, size }), className)} {...props} />;
}
