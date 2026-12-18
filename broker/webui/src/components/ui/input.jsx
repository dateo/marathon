import { cn } from "@/lib/utils";

const field = "w-full rounded-md border border-line-strong bg-surface px-2.5 text-table text-fg placeholder:text-faint hover:border-faint pointer-coarse:min-h-target-touch";

export function Input({ className, invalid, ...props }) {
  return <input className={cn(field, "h-8", invalid && "border-danger", className)} autoComplete="off" {...props} />;
}
// Select: a native drop-down, drawn like Input (the phone shows its own picker).
export function Select({ className, invalid, ...props }) {
  return <select className={cn(field, "h-8 pr-7", invalid && "border-danger", className)} {...props} />;
}
export function Textarea({ className, ...props }) {
  return <textarea className={cn(field, "min-h-24 resize-y py-2", className)} autoComplete="off" {...props} />;
}
export function Label({ className, ...props }) {
  return <label className={cn("text-label text-fg", className)} {...props} />;
}
export function Field({ label, htmlFor, help, error, children }) {
  return (
    <div className="flex flex-col gap-1.5">
      {label && <Label htmlFor={htmlFor}>{label}</Label>}
      {children}
      {help && <span className="text-caption text-faint">{help}</span>}
      {error && <span role="alert" className="text-caption text-danger">{error}</span>}
    </div>
  );
}
