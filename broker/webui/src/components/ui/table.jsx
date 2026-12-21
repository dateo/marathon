import { useState } from "react";
import { ArrowDown, ArrowUp, ArrowUpDown } from "lucide-react";
import { RegionState, Skeleton } from "@/components/ui/region-state";
import { cn } from "@/lib/utils";

// DataTable (dateo DataTable): one table for every list. A real <table> with
// <th scope="col">, a sticky bg-subtle header, 40px rows, and aria-sort on the
// columns that sort. Below a 560px container (not window: a table in a narrow
// panel does it too) the same rows become a card list (index.css, .dt): the
// title cell on top, the status cell top right, the meta cells below as
// captions with their label, body cells full width, hidden cells gone, and the
// ⋯ cell bottom right. A link marked data-row-link makes the whole card its target.
//
// columns: [{ key, header, label, cell(row), card, align, sort, className, headClassName, help }]
//   header: what the head shows (text or a node); label: its words, for the
//     card's caption and the sort button's name (default: header, if text).
//   card: "title" | "status" | "meta" (default) | "body" | "more" | "hide";
//     cardLabel: false shows a meta value without its label.
//   table: false keeps a column out of the table (the ⋯ link of a card).
//   sort: a function giving the value to sort by (the table sorts), or true
//     when the page sorts (sortBy and onSort, the order in the address).
//   sortFirst: "asc" | "desc", the first direction (numbers start descending).
//   help: a node after the head's words (a HelpPopover).
// rows, rowKey(row). selected(row): the open row (bg-selected).
// onRowClick(row): a click anywhere on the row but its controls.
// sortBy {key, dir} with onSort(key, dir): the page owns the order; or
// defaultSort {key, dir}: the table does. limit: rows shown, after sorting.
// status, object, error, onRetry: RegionState for loading and error; empty: what
// shows for no rows. foot: <tr> rows for a <tfoot>.
export function DataTable({ columns, rows, rowKey, label, selected, onRowClick, sortBy, onSort, defaultSort, limit,
  status = "ready", object = "rows", error, onRetry, empty, foot, className }) {
  const [own, setOwn] = useState(defaultSort || null);
  const order = sortBy !== undefined ? sortBy : own;
  const cols = columns.filter(Boolean);
  const words = (c) => c.label ?? (typeof c.header === "string" ? c.header : c.key);

  if (status !== "ready") {
    return <RegionState status={status} object={object} error={error} onRetry={onRetry} className="mx-4 mb-4" skeleton={<SkeletonRows columns={cols} />} />;
  }
  if (!rows.length) return empty ?? null;

  let shown = rows;
  const by = order && cols.find((c) => c.key === order.key);
  if (by && typeof by.sort === "function" && sortBy === undefined) {
    const v = by.sort, sign = order.dir === "asc" ? 1 : -1;
    shown = [...rows].sort((a, b) => {
      const x = v(a), y = v(b);
      return sign * (typeof x === "string" || typeof y === "string" ? String(x ?? "").localeCompare(String(y ?? "")) : (x ?? 0) - (y ?? 0));
    });
  }
  if (limit != null) shown = shown.slice(0, limit);

  const toggle = (c) => {
    const first = c.sortFirst || (c.align === "right" ? "desc" : "asc");
    const dir = order?.key === c.key ? (order.dir === "asc" ? "desc" : "asc") : first;
    if (sortBy !== undefined) onSort?.(c.key, dir); else setOwn({ key: c.key, dir });
  };

  return (
    <div className={cn("dt", className)}>
      <div className="overflow-x-auto">
        <table aria-label={label} className="w-full border-separate border-spacing-0 text-table">
          <thead>
            <tr>
              {cols.map((c) => {
                const on = order?.key === c.key;
                const Icon = on ? (order.dir === "asc" ? ArrowUp : ArrowDown) : ArrowUpDown;
                return (
                  <th key={c.key} scope="col" data-table={c.table === false ? "off" : undefined}
                    aria-sort={c.sort ? (on ? (order.dir === "asc" ? "ascending" : "descending") : "none") : undefined}
                    className={cn("sticky top-0 z-sticky h-9 whitespace-nowrap border-b border-line bg-subtle px-3 text-left font-medium text-muted", c.align === "right" && "text-right", c.headClassName)}>
                    <span className="inline-flex items-center gap-0.5">
                      {c.sort ? (
                        <button type="button" onClick={() => toggle(c)}
                          className={cn("-mx-1 inline-flex min-h-control-h-sm cursor-pointer items-center gap-1 rounded-sm border-0 bg-transparent px-1 font-medium text-muted hover:text-fg pointer-coarse:min-h-target-touch", on && "text-fg", c.align === "right" && "flex-row-reverse")}>
                          {c.header}<Icon className={cn("size-3.5", !on && "opacity-50")} aria-hidden />
                        </button>
                      ) : c.header}
                      {c.help}
                    </span>
                  </th>
                );
              })}
            </tr>
          </thead>
          <tbody>
            {shown.map((row) => {
              const sel = selected?.(row) || false;
              return (
                <tr key={rowKey(row)} data-selected={sel || undefined} data-clickable={onRowClick ? "" : undefined}
                  onClick={onRowClick ? (e) => { if (!e.target.closest("a, button, input, label, [role=switch], [role=checkbox], dialog")) onRowClick(row, e); } : undefined}
                  className={cn("[&>td]:transition-colors [&>td]:duration-in", onRowClick && "cursor-pointer hover:[&>td]:bg-hover", sel && "[&>td]:bg-selected")}>
                  {cols.map((c) => {
                    const card = c.card || "meta";
                    return (
                      <td key={c.key} data-card={card} data-table={c.table === false ? "off" : undefined}
                        data-label={card === "meta" && c.cardLabel !== false ? words(c) : undefined}
                        className={cn("h-10 border-b border-line px-3 py-1 align-middle", c.align === "right" && "text-right tabular-nums", c.className)}>
                        {c.cell(row, sel)}
                      </td>
                    );
                  })}
                  {/* In a card, the line break after the title and status (index.css). */}
                  <td data-card="break" aria-hidden="true" />
                </tr>
              );
            })}
          </tbody>
          {foot && <tfoot>{foot}</tfoot>}
        </table>
      </div>
    </div>
  );
}

// Loading: skeleton rows in the columns the table will have (LoadingStates).
function SkeletonRows({ columns }) {
  const shown = columns.filter((c) => c.table !== false && c.card !== "more");
  return (
    <div className="flex flex-col gap-3 py-2">
      {[0, 1, 2, 3, 4].map((r) => (
        <div key={r} className="flex gap-4">
          {shown.map((c, i) => <Skeleton key={c.key} className={cn("h-3", i === 0 ? "w-1/4" : "flex-1")} />)}
        </div>
      ))}
    </div>
  );
}

// FootCell: a cell of a DataTable's tfoot row.
export function FootCell({ className, ...props }) {
  return <td className={cn("h-10 border-t border-line px-3 font-medium", className)} {...props} />;
}
