import { cn } from "@/lib/utils";

export function Card({ className, ...props }) {
  return <section className={cn("rounded-lg border border-line bg-surface shadow-sm", className)} {...props} />;
}
export function CardHeader({ className, ...props }) {
  return <div className={cn("flex min-h-12 flex-wrap items-center gap-2 px-4 py-3", className)} {...props} />;
}
export function CardTitle({ className, ...props }) {
  return <h3 className={cn("m-0 text-body font-semibold", className)} {...props} />;
}
export function CardContent({ className, ...props }) {
  return <div className={cn("px-4 pb-4", className)} {...props} />;
}
