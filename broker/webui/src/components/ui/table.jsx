import { cn } from "@/lib/utils";

// dateo DataTable look: bg-subtle sticky header, 40px rows, hover and selection grounds.
export function Table({ className, ...props }) {
  return (
    <div className="overflow-x-auto">
      <table className={cn("w-full border-separate border-spacing-0 text-table", className)} {...props} />
    </div>
  );
}
export function TableHead({ className, ...props }) {
  return (
    <th
      className={cn("sticky top-0 z-sticky h-9 whitespace-nowrap border-b border-line bg-subtle px-3 text-left font-medium text-muted", className)}
      {...props}
    />
  );
}
export function TableRow({ className, selected, ...props }) {
  return (
    <tr
      className={cn("cursor-pointer [&>td]:transition-colors [&>td]:duration-in hover:[&>td]:bg-hover", selected && "[&>td]:bg-selected", className)}
      {...props}
    />
  );
}
export function TableCell({ className, ...props }) {
  return <td className={cn("h-10 border-b border-line px-3 py-1 align-middle", className)} {...props} />;
}
