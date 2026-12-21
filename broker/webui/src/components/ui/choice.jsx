import { RadioGroup as RG, Checkbox as CB, Switch as SW } from "radix-ui";
import { Check } from "lucide-react";
import { cn } from "@/lib/utils";

// RadioGroup and Checkbox as in shadcn/ui, drawn the dateo way (FormField).
export function RadioGroup({ className, ...props }) {
  return <RG.Root className={cn("flex flex-col gap-1", className)} {...props} />;
}
export function RadioItem({ value, label, id }) {
  return (
    <label htmlFor={id} className="flex min-h-6 cursor-pointer items-center gap-2 text-body pointer-coarse:min-h-target-touch">
      <RG.Item id={id} value={value}
        className="grid size-4 shrink-0 place-items-center rounded-full border border-line-strong bg-surface data-[state=checked]:border-brand">
        <RG.Indicator className="size-2 rounded-full bg-brand" />
      </RG.Item>
      <span>{label}</span>
    </label>
  );
}
export function CheckItem({ checked, onCheckedChange, label, id }) {
  return (
    <label htmlFor={id} className="flex min-h-6 cursor-pointer items-center gap-2 text-body pointer-coarse:min-h-target-touch">
      <CB.Root id={id} checked={checked} onCheckedChange={onCheckedChange}
        className="grid size-4 shrink-0 place-items-center rounded-sm border border-line-strong bg-surface data-[state=checked]:border-brand data-[state=checked]:bg-brand">
        <CB.Indicator><Check className="size-3 text-brand-ink" strokeWidth={3} /></CB.Indicator>
      </CB.Root>
      <span>{label}</span>
    </label>
  );
}

// Switch: an on/off setting that takes effect when saved (shadcn/ui's Switch).
// It is drawn 36 × 20px and takes taps on target-touch (44px) around it on a
// touch screen (touch-hit, index.css).
export function Switch({ className, ...props }) {
  return (
    <SW.Root className={cn("touch-hit inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-full border border-transparent bg-line-strong p-0.5 transition-colors data-[state=checked]:bg-brand disabled:cursor-not-allowed disabled:opacity-50", className)} {...props}>
      <SW.Thumb className="block size-4 rounded-full bg-surface shadow-sm transition-transform data-[state=checked]:translate-x-4" />
    </SW.Root>
  );
}
