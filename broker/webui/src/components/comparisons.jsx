// A/B comparisons (#112): the same task run once per model tier (phei
// team_spawn compare_tiers), with cost and outcome per variant side by side.
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { taskStatus } from "@/lib/taskcost";
import { compact, pct, plural, usd, usdExact } from "@/lib/format";

export function duration(ms) {
  if (ms == null) return "—";
  const min = Math.round(ms / 60000);
  return min < 60 ? `${min} min` : `${Math.floor(min / 60)} h ${String(min % 60).padStart(2, "0")} min`;
}

// exact: the page's "Exact figures" (full numbers instead of rounded ones).
const ROWS = [
  ["Outcome", (v) => <Badge tone={taskStatus(v.status).tone}>{taskStatus(v.status).word}</Badge>],
  ["Cost", (v, exact) => (exact ? usdExact(v.cost) : usd(v.cost))],
  ["Output tokens", (v, exact) => (exact ? v.out.toLocaleString() : compact(v.out))],
  ["Input tokens", (v, exact) => (exact ? v.input.toLocaleString() : compact(v.input))],
  ["From the cache", (v) => (v.cacheShare == null ? "—" : pct(v.cacheShare))],
  ["Duration", (v) => duration(v.duration)],
  ["Retries", (v) => v.retries.toLocaleString()],
  ["Compactions", (v) => v.compactions.toLocaleString()],
];

function Comparison({ c, exact }) {
  return (
    <section className="flex min-w-0 flex-col gap-2 rounded-md border border-line p-3" aria-label={`Comparison: ${c.title}`}>
      <div className="flex flex-wrap items-baseline gap-2">
        <span className="min-w-0 flex-1 break-words font-medium text-fg">{c.title}</span>
        {c.team && <span className="text-caption text-faint">{c.team}</span>}
      </div>
      <div className="overflow-x-auto">
        <table className="w-full border-collapse text-table">
          <thead>
            <tr>
              <th className="py-1 pr-3 text-left font-normal text-muted"><span className="sr-only">Figure</span></th>
              {c.variants.map((v) => (
                <th key={v.id} className="py-1 pl-3 text-right font-medium text-fg">
                  {v.label && `${v.label}: `}{v.tier}
                  {c.best === v.id && <span className="block text-caption font-normal text-success">done for the least</span>}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {ROWS.map(([name, cell]) => (
              <tr key={name} className="border-t border-line">
                <th scope="row" className="py-1 pr-3 text-left font-normal text-muted">{name}</th>
                {c.variants.map((v) => <td key={v.id} className="py-1 pl-3 text-right tabular-nums">{cell(v, exact)}</td>)}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {!c.finished && <span className="text-caption text-faint">Still running: the figures grow until every variant is done or failed.</span>}
      {c.finished && !c.best && <span className="text-caption text-faint">No variant got the task done.</span>}
    </section>
  );
}

export function Comparisons({ list, during, exact = false }) {
  if (!list.length) return null;
  return (
    <Card className="col-span-12 min-w-0">
      <CardHeader>
        <CardTitle>A/B comparisons</CardTitle>
        <span className="text-caption text-faint">{plural(list.length, "comparison")} {during}: the same task once per model tier, judged by the same check</span>
      </CardHeader>
      <div className="grid gap-4 px-4 pb-4 [grid-template-columns:repeat(auto-fill,minmax(min(100%,380px),1fr))]">
        {list.map((c) => <Comparison key={c.id} c={c} exact={exact} />)}
      </div>
    </Card>
  );
}
