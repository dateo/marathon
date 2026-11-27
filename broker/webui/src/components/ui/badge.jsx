import { cva } from "class-variance-authority";
import { cn } from "@/lib/utils";

// dateo StatusBadge: a state word on its -soft ground, never colour alone.
const badgeVariants = cva(
  "inline-flex h-[22px] items-center gap-1 whitespace-nowrap rounded-sm px-2 text-caption font-medium [&_svg]:size-3.5",
  {
    variants: {
      tone: {
        neutral: "bg-subtle text-muted",
        info: "bg-brand-soft text-brand",
        success: "bg-success-soft text-success",
        warning: "bg-warning-soft text-warning",
        danger: "bg-danger-soft text-danger",
      },
    },
    defaultVariants: { tone: "neutral" },
  },
);

export function Badge({ className, tone, ...props }) {
  return <span className={cn(badgeVariants({ tone }), className)} {...props} />;
}
