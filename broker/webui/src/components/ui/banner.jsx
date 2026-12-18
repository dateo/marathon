import { useId } from "react";
import { cva } from "class-variance-authority";
import { CircleX, Info, TriangleAlert, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

// dateo Banner: a condition that lasts, in place above the page or region it
// concerns, until the condition ends. No motion; it is never a toast. Danger
// is an alert (announced once), info and warning are polite status. The tone
// picks the icon; title and text are slots, actions are Buttons (at most two,
// the primary last). onClose only when nothing else depends on it.
const bannerVariants = cva(
  "flex items-start gap-3 rounded-md border px-4 py-3 text-table text-fg max-sm:flex-wrap",
  {
    variants: {
      tone: {
        info: "border-brand-soft bg-brand-soft",
        warning: "border-warning-soft bg-warning-soft",
        danger: "border-danger-soft bg-danger-soft",
      },
    },
    defaultVariants: { tone: "info" },
  },
);
const ICON = { info: [Info, "text-brand"], warning: [TriangleAlert, "text-warning"], danger: [CircleX, "text-danger"] };

export function Banner({ tone = "info", title, text, actions, onClose, className }) {
  const id = useId();
  const [Icon, ink] = ICON[tone];
  return (
    <div role={tone === "danger" ? "alert" : "status"} aria-labelledby={id} className={cn(bannerVariants({ tone }), className)}>
      <Icon className={cn("mt-0.5 size-4 shrink-0", ink)} aria-hidden />
      <div className="min-w-0 flex-1 text-pretty max-sm:basis-[calc(100%-2.5rem)]">
        <strong id={id} className="font-semibold">{title}</strong>{text && <> {text}</>}
      </div>
      {actions && <div className="flex shrink-0 items-center gap-2 max-sm:order-last max-sm:basis-full max-sm:pl-7 max-sm:[&>*]:flex-1">{actions}</div>}
      {onClose && (
        <Button variant="ghost" size="sm" aria-label="Dismiss" title="Dismiss" onClick={onClose}
          className="-my-1 -mr-2 size-7 shrink-0 px-0 text-muted pointer-coarse:size-target-touch">
          <X aria-hidden />
        </Button>
      )}
    </div>
  );
}
