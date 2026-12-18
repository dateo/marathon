import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { agentNumber } from "@/lib/format";
import { AgentChip } from "@/components/common";

// Charts drawn by hand in SVG (the CSP allows no inline styles or eval, and the
// page needs only these). Marks follow the dataviz rules: columns at most 24 px,
// 4 px rounded data end, square at the baseline, 2 px surface gap between stacked
// segments, hairline solid grid in chart-grid, text in text tokens only, agents in
// their chart-N colour, a legend, one direct label (the peak), hover and keyboard
// readouts, and a table view.

const series = (agent) => `var(--chart-${agentNumber(agent)})`;

function useWidth() {
  const ref = useRef(null);
  const [w, setW] = useState(0);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    setW(el.clientWidth);
    const ro = new ResizeObserver(([e]) => setW(Math.round(e.contentRect.width)));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  return [ref, w];
}

// Clean axis maximum and step: 1, 2, 2.5 or 5 × 10^n.
function niceScale(max, ticks = 4) {
  if (!(max > 0)) return { top: 1, step: 0.25 };
  const raw = max / ticks;
  const mag = 10 ** Math.floor(Math.log10(raw));
  const step = [1, 2, 2.5, 5, 10].map((f) => f * mag).find((s) => s >= raw);
  return { top: step * Math.ceil(max / step), step };
}

// Column path with the data end rounded (r) and the baseline square.
function column(x, y, w, h, r) {
  r = Math.min(r, w / 2, h);
  return `M${x},${y + h}V${y + r}Q${x},${y} ${x + r},${y}H${x + w - r}Q${x + w},${y} ${x + w},${y + r}V${y + h}Z`;
}

export function Legend({ agents }) {
  return (
    <ul className="m-0 flex list-none flex-wrap gap-x-4 gap-y-1 p-0 text-caption text-muted" aria-label="Legend">
      {agents.map((a) => (
        <li key={a} className="inline-flex items-center gap-1.5" translate="no">
          <i className="size-2.5 rounded-[2px]" style={{ background: series(a) }} aria-hidden />{a}
        </li>
      ))}
    </ul>
  );
}

/**
 * buckets: [{ key, label, title, values: { agent: number } }], agents in stack order.
 * fmt formats values, tick formats axis labels.
 */
export function StackedColumns({ buckets, agents, fmt, tick, height = 236, summary }) {
  const [ref, width] = useWidth();
  const [active, setActive] = useState(null);
  const n = buckets.length;
  const totals = buckets.map((b) => agents.reduce((s, a) => s + (b.values[a] || 0), 0));
  const max = Math.max(0, ...totals);
  const { top, step } = niceScale(max);
  const ticks = [];
  for (let v = 0; v <= top + step / 2; v += step) ticks.push(v);

  const left = Math.max(...ticks.map((t) => tick(t).length)) * 7 + 10;
  const padTop = 20, padBottom = 24;
  const plotW = Math.max(0, width - left - 4), plotH = height - padTop - padBottom;
  const slot = n ? plotW / n : 0;
  const barW = Math.max(2, Math.min(24, slot * 0.62));
  const y = (v) => padTop + plotH - (v / top) * plotH;
  const peak = totals.indexOf(max);

  // X labels: as many as fit (about one per 46 px), anchored at the newest bucket.
  const every = Math.max(1, Math.ceil(n / Math.max(1, Math.floor(plotW / 46))));

  useEffect(() => { if (active !== null && active >= n) setActive(null); }, [n, active]);

  const onKey = (e) => {
    if (!n) return;
    if (e.key === "ArrowRight" || e.key === "ArrowLeft") {
      e.preventDefault();
      const d = e.key === "ArrowRight" ? 1 : -1;
      setActive((i) => (i === null ? (d > 0 ? 0 : n - 1) : Math.min(n - 1, Math.max(0, i + d))));
    } else if (e.key === "Home" || e.key === "End") {
      e.preventDefault();
      setActive(e.key === "Home" ? 0 : n - 1);
    } else if (e.key === "Escape") setActive(null);
  };

  const tipLeft = active === null ? 0 : left + slot * active + slot / 2;
  return (
    <div ref={ref} className="relative w-full select-none" onPointerLeave={() => setActive(null)}>
      {width > 0 && (
        <svg width={width} height={height} role="img" aria-label={summary} tabIndex={0} onKeyDown={onKey}
          onBlur={() => setActive(null)} className="block rounded-sm outline-offset-2 tabular-nums">
          {ticks.map((t) => (
            <g key={t}>
              <line x1={left} x2={width - 4} y1={Math.round(y(t)) + 0.5} y2={Math.round(y(t)) + 0.5} style={{ stroke: "var(--chart-grid)" }} strokeWidth={1} />
              <text x={left - 8} y={y(t)} dy="0.32em" textAnchor="end" className="fill-faint text-caption">{tick(t)}</text>
            </g>
          ))}
          {buckets.map((b, i) => {
            const x = left + slot * i + (slot - barW) / 2;
            let acc = 0;
            const segs = agents.filter((a) => b.values[a] > 0);
            const dim = active !== null && active !== i;
            return (
              <g key={b.key} opacity={dim ? 0.45 : 1} className="transition-opacity duration-in">
                {segs.map((a, j) => {
                  const v = b.values[a];
                  const y0 = y(acc), y1 = y(acc + v);
                  acc += v;
                  const gap = j > 0 ? 2 : 0; // surface gap under every segment but the first
                  const h = Math.max(0, y0 - y1 - gap);
                  if (h <= 0) return null;
                  const isTop = j === segs.length - 1;
                  return isTop
                    ? <path key={a} d={column(x, y1, barW, h, 4)} style={{ fill: series(a) }} />
                    : <rect key={a} x={x} y={y1} width={barW} height={h} style={{ fill: series(a) }} />;
                })}
                {i % every === (n - 1) % every && (
                  <text x={x + barW / 2} y={height - 6} textAnchor="middle" className="fill-faint text-caption">{b.label}</text>
                )}
                {i === peak && max > 0 && active === null && (
                  <text x={x + barW / 2} y={y(totals[i]) - 6} textAnchor="middle" className="fill-muted text-caption font-medium">{fmt(totals[i])}</text>
                )}
                <rect x={left + slot * i} y={padTop} width={slot} height={plotH} fill="transparent"
                  onPointerEnter={() => setActive(i)} onPointerDown={() => setActive(i)} />
              </g>
            );
          })}
        </svg>
      )}
      {active !== null && buckets[active] && (
        <div role="status" className="pointer-events-none absolute top-1 z-popover w-[184px] rounded-md border border-line bg-surface px-3 py-2 text-caption shadow-md"
          style={{ left: tipLeft + slot / 2 + 192 <= width ? tipLeft + slot / 2 + 4 : Math.max(0, tipLeft - slot / 2 - 188) }}>
          <p className="m-0 mb-1 font-medium text-muted">{buckets[active].title}</p>
          {[...agents].reverse().filter((a) => buckets[active].values[a] > 0).map((a) => (
            <p key={a} className="m-0 flex items-center gap-2">
              <i className="h-0.5 w-2.5 shrink-0 rounded-full" style={{ background: series(a) }} aria-hidden />
              <b className="font-semibold tabular-nums text-fg">{fmt(buckets[active].values[a])}</b>
              <span className="truncate text-muted" translate="no">{a}</span>
            </p>
          ))}
          <p className="m-0 mt-1 flex justify-between gap-3 border-t border-line pt-1">
            <span className="text-muted">Total</span><b className="font-semibold tabular-nums text-fg">{fmt(totals[active])}</b>
          </p>
        </div>
      )}
    </div>
  );
}

export function ChartTable({ buckets, agents, fmt, caption }) {
  return (
    <div className="max-h-[236px] overflow-auto rounded-sm border border-line">
      <table className="w-full border-separate border-spacing-0 text-table tabular-nums">
        <caption className="sr-only">{caption}</caption>
        <thead>
          <tr>
            <th className="sticky top-0 h-8 border-b border-line bg-subtle px-3 text-left font-medium text-muted">Period</th>
            {agents.map((a) => <th key={a} className="sticky top-0 h-8 border-b border-line bg-subtle px-3 text-right font-medium text-muted"><AgentChip agent={a} /></th>)}
            <th className="sticky top-0 h-8 border-b border-line bg-subtle px-3 text-right font-medium text-muted">Total</th>
          </tr>
        </thead>
        <tbody>
          {[...buckets].reverse().map((b) => (
            <tr key={b.key}>
              <td className="h-8 border-b border-line px-3 whitespace-nowrap">{b.title}</td>
              {agents.map((a) => <td key={a} className="h-8 border-b border-line px-3 text-right">{fmt(b.values[a] || 0)}</td>)}
              <td className="h-8 border-b border-line px-3 text-right font-medium">{fmt(agents.reduce((s, a) => s + (b.values[a] || 0), 0))}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// Meter (dateo/dataviz): the fill carries severity, the track is the same ground
// lighter; the share is always printed beside it, so colour is never alone.
export function Meter({ value, label }) {
  const v = Math.max(0, Math.min(100, value || 0));
  const tone = v >= 90 ? "bg-danger" : v >= 75 ? "bg-warning" : "bg-brand";
  return (
    <span className="flex h-1.5 w-full overflow-hidden rounded-full bg-subtle" role="meter" aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(v)} aria-label={label}>
      <span className={`h-full rounded-full ${tone}`} style={{ width: `${v}%` }} />
    </span>
  );
}

// Ranked bars, one hue (dateo bar-row): name, bar, value.
export function BarRows({ rows, fmt, sub }) {
  const max = Math.max(0, ...rows.map((r) => r.value));
  return (
    <ul className="m-0 flex list-none flex-col gap-3 p-0">
      {rows.map((r) => (
        <li key={r.key} className="flex flex-col gap-1">
          <div className="flex items-baseline justify-between gap-3 text-table">
            <span className="truncate font-medium text-fg">{r.label}</span>
            <span className="shrink-0 tabular-nums text-fg">{fmt(r.value)}</span>
          </div>
          <span className="block h-2 overflow-hidden rounded-sm bg-subtle" aria-hidden>
            <span className="block h-full rounded-sm" style={{ width: `${max ? Math.max(1, (r.value / max) * 100) : 0}%`, background: "var(--chart-8)" }} />
          </span>
          {sub && <span className="text-caption text-faint tabular-nums">{sub(r)}</span>}
        </li>
      ))}
    </ul>
  );
}
