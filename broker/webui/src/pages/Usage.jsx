import { useEffect, useMemo, useRef, useState } from "react";
import { ArrowDownRight, ArrowUpRight, ChartColumn, Coins, Gauge, Info, Table2, Zap, DatabaseZap } from "lucide-react";
import { Card, CardHeader, CardTitle, CardContent } from "@/components/ui/card";
import { Segment, SegmentedControl } from "@/components/ui/toggle-group";
import { HelpPopover, Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Table, TableHead, TableRow, TableCell } from "@/components/ui/table";
import { AgentChip, EmptyState, useTick } from "@/components/common";
import { RegionState, Skeleton, regionStatus } from "@/components/ui/region-state";
import { StackedColumns, ChartTable, Legend, Meter, BarRows } from "@/components/charts";
import { api, SignedOut } from "@/lib/api";
import { taskCosts, taskStatus } from "@/lib/taskcost";
import { agentNumber, compact, rel, absFmt, timeFmt, shortPath, plural, usd, usdExact, usdAxis, pct, untilLong } from "@/lib/format";
import { budgetWords } from "@/lib/budget";
import { cacheShare, lowCache } from "@/lib/cacheshare";
import { Comparisons } from "@/components/comparisons";

// Usage: tokens and their cost at API list prices, per agent, model and session.
// The range and the metric live in the URL (#/usage?range=7d&metric=cost).

export const RANGES = { today: "Today", "7d": "7 days", "30d": "30 days" };
const DURING = { today: "today", "7d": "in the last 7 days", "30d": "in the last 30 days" };
const METRICS = { cost: "Cost", tokens: "Output tokens" };
const LIMIT_NAMES = { five_hour: "5-hour", seven_day: "Weekly", seven_day_opus: "Weekly Opus", seven_day_sonnet: "Weekly Sonnet" };
const limitName = (k) => LIMIT_NAMES[k] || k.replace(/^seven_day_/, "Weekly ").replace(/_/g, " ");
const PLAN = { max: "Max", pro: "Pro", team: "Team", enterprise: "Enterprise", free: "Free" };

const dayDate = (s) => { const [y, m, d] = s.split("-").map(Number); return new Date(y, m - 1, d); };
const fmtWeekday = new Intl.DateTimeFormat(undefined, { weekday: "short" });
const fmtDayMonth = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short" });
const fmtDayLong = new Intl.DateTimeFormat(undefined, { weekday: "long", day: "numeric", month: "long" });
const fmtHour = new Intl.DateTimeFormat(undefined, { hour: "numeric" });
const fmtClock = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit" });

function emptyTotals() { return { cost: 0, out: 0, input: 0, cr: 0, n: 0 }; }
function addRow(t, r) { t.cost += r.cost; t.out += r.out; t.input += r.in + r.cw5 + r.cw1 + r.cr; t.cr += r.cr; t.n += r.n; return t; }

function useUsage(onSignedOut) {
  const [data, setData] = useState(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const reload = useRef(async () => {});
  useEffect(() => {
    let stop = false;
    const load = async () => {
      if (document.hidden) return;
      setLoading(true);
      try {
        const d = await api(`/api/usage?tz=${-new Date().getTimezoneOffset()}`);
        if (!stop) { setData(d); setError(""); }
      } catch (e) {
        if (e instanceof SignedOut) { onSignedOut(); return; }
        if (!stop) setError(e.message || "no answer");
      } finally { if (!stop) setLoading(false); }
    };
    reload.current = load;
    load();
    const t = setInterval(load, 60000);
    document.addEventListener("visibilitychange", load);
    return () => { stop = true; clearInterval(t); document.removeEventListener("visibilitychange", load); };
  }, [onSignedOut]);
  return { data, error, loading, reload: () => reload.current() };
}

// Segmented: a SegmentedControl whose choice is in the page's address.
function Segmented({ label, options, value, href }) {
  return (
    <SegmentedControl aria-label={label} value={value} onValueChange={(k) => { location.href = href(k); }}>
      {Object.entries(options).map(([k, v]) => <Segment key={k} value={k}>{v}</Segment>)}
    </SegmentedControl>
  );
}

function Kpi({ icon: Icon, label, value, unit, foot, title }) {
  return (
    <Card className="col-span-6 flex min-h-[118px] flex-col gap-1.5 p-4 lg:col-span-3">
      <span className="flex items-center gap-1.5 text-label text-muted"><Icon className="size-4" aria-hidden />{label}</span>
      <span className="text-kpi tabular-nums text-fg" title={title}>
        {value}{unit && <small className="ml-1 text-table font-normal tracking-normal text-faint">{unit}</small>}
      </span>
      <span className="mt-auto flex flex-wrap items-center gap-x-2 text-caption text-faint">{foot}</span>
    </Card>
  );
}

function Delta({ now, before, what }) {
  if (!before) return <span>No {what} to compare with</span>;
  const d = (now - before) / before;
  const Icon = d >= 0 ? ArrowUpRight : ArrowDownRight;
  return (
    <span className="inline-flex items-center gap-1">
      <Icon className="size-3.5 text-muted" aria-hidden />
      <span className="text-muted tabular-nums">{d >= 0 ? "+" : "−"}{pct(Math.abs(d))}</span> vs the {what}
    </span>
  );
}

export function UsagePage({ range: rangeIn, metric: metricIn, onSignedOut }) {
  useTick(30000);
  const range = RANGES[rangeIn] ? rangeIn : "7d";
  const metric = METRICS[metricIn] ? metricIn : "cost";
  const { data, error, loading, reload } = useUsage(onSignedOut);
  const [asTable, setAsTable] = useState(false);
  const [allSessions, setAllSessions] = useState(false);
  const [allTasks, setAllTasks] = useState(false);
  const href = (r, m) => `#/usage?range=${r}&metric=${m}`;

  const v = useMemo(() => {
    if (!data) return null;
    const nDays = data.days.length;
    const span = range === "today" ? 1 : range === "7d" ? 7 : 30;
    const from = nDays - span;
    const inRange = (d) => d >= from;
    const inPrev = (d) => d >= from - span && d < from;
    const agents = [...new Set([...data.agents.map((a) => a.agent), ...data.daily.map((r) => r.agent)])]
      .sort((a, b) => agentNumber(a) - agentNumber(b) || a.localeCompare(b));

    const total = emptyTotals(), prev = emptyTotals();
    const byAgent = Object.fromEntries(agents.map((a) => [a, emptyTotals()]));
    const byModel = {};
    for (const r of data.daily) {
      if (inRange(r.d)) {
        addRow(total, r);
        addRow(byAgent[r.agent], r);
        addRow((byModel[r.model] ||= emptyTotals()), r);
      } else if (inPrev(r.d)) addRow(prev, r);
    }
    const pick = metric === "cost" ? (t) => t.cost : (t) => t.out;

    // Chart buckets: hours for today, days otherwise.
    let buckets;
    if (range === "today") {
      // The hours of today (local), so the chart adds up to the tiles; later hours stay empty.
      const midnight = dayDate(data.days[nDays - 1]).getTime() / 1000;
      buckets = Array.from({ length: 24 }, (_, h) => {
        const start = midnight + h * 3600, i = data.hours.indexOf(start);
        return { key: start, label: fmtHour.format(new Date(start * 1000)),
          title: `${fmtClock.format(new Date(start * 1000))} – ${fmtClock.format(new Date((start + 3600) * 1000))}`,
          values: Object.fromEntries(agents.map((a) => { const c = i >= 0 && data.hourly[a]?.[i]; return [a, c ? (metric === "cost" ? c[3] : c[1]) : 0]; })) };
      });
    } else {
      buckets = data.days.slice(from).map((s, j) => {
        const d = dayDate(s);
        const values = Object.fromEntries(agents.map((a) => [a, 0]));
        for (const r of data.daily) if (r.d === from + j) values[r.agent] += pick({ cost: r.cost, out: r.out });
        return { key: s, label: span === 7 ? fmtWeekday.format(d) : fmtDayMonth.format(d), title: fmtDayLong.format(d), values };
      });
    }

    const models = Object.entries(byModel).map(([m, t]) => ({ key: m, label: m, value: pick(t), t }))
      .filter((r) => r.t.n > 0).sort((a, b) => b.value - a.value || a.label.localeCompare(b.label));

    const sessions = data.sessions.map((s) => {
      const t = { cost: 0, out: 0, input: 0, cr: 0, n: 0 };
      for (const [d, cost, out, input, cr, n] of s.days) if (inRange(d)) { t.cost += cost; t.out += out; t.input += input; t.cr += cr; t.n += n; }
      return { ...s, t };
    }).filter((s) => s.t.n > 0).sort((a, b) => pick(b.t) - pick(a.t) || b.last - a.last);
    for (const s of sessions) byAgent[s.agent] && (byAgent[s.agent].sessions = (byAgent[s.agent].sessions || 0) + 1);

    // Highest current plan use over all accounts (the 5-hour window first).
    let busiest = null;
    for (const a of data.agents) {
      const l = a.limits?.five_hour;
      if (l && (!busiest || l.utilization > busiest.l.utilization)) busiest = { agent: a.agent, l };
    }
    const latest = data.agents.reduce((m, a) => (new Date(a.updated) > m ? new Date(a.updated) : m), new Date(0));
    const tasks = taskCosts(sessions, data.tasks || {});
    tasks.tasks.sort((a, b) => pick(b.t) - pick(a.t) || b.last - a.last);
    return { agents, total, prev, byAgent, models, buckets, sessions, tasks, busiest, latest, span };
  }, [data, range, metric]);

  const fmt = metric === "cost" ? usd : compact;
  const tick = metric === "cost" ? usdAxis : compact;
  const chartTitle = `${METRICS[metric]} per ${range === "today" ? "hour today" : "day"}`;
  const noData = data && data.agents.length === 0;

  return (
    <main id="main" className="mx-auto flex w-full max-w-[1600px] flex-col gap-4 p-3 sm:p-6">
      <header className="flex flex-wrap items-end gap-x-6 gap-y-3">
        <div className="min-w-0 flex-1">
          <h1 className="m-0 text-page-title text-balance">Usage</h1>
          <p className="m-0 text-table text-muted">
            {!data ? ""
              : noData ? "No reports yet"
              : <>Tokens of {plural(data.agents.length, "account")} and what they would cost at API prices. <span title={absFmt.format(v.latest)}>Updated {timeFmt.format(v.latest)}</span>, every minute.</>}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Segmented label="Time range" options={RANGES} value={range} href={(r) => href(r, metric)} />
          <Segmented label="Measure" options={METRICS} value={metric} href={(m) => href(range, m)} />
        </div>
      </header>

      {error && data && (
        <p role="alert" className="m-0 text-caption text-danger">The broker did not answer the last refresh ({error}). The figures below are from {timeFmt.format(v.latest)}; the page retries every minute.</p>
      )}
      {!data && <RegionState status={regionStatus(data, error)} object="usage figures" error={error} onRetry={reload} skeleton={<UsageSkeleton />} />}
      {noData && (
        <Card><EmptyState icon={ChartColumn} title="No usage reports yet">
          The inbox relay in each agent reports its token use every minute. It is part of the agent image: rebuild the agents once (stackctl, Containers, u).
        </EmptyState></Card>
      )}

      {v && !noData && (
        <div className={`grid grid-cols-12 gap-4 transition-opacity duration-in ${loading ? "opacity-80" : ""}`}>
          <Kpi icon={Coins} label="Cost at API prices" value={usd(v.total.cost)} title={usdExact(v.total.cost)}
            foot={range === "30d" ? <span>{usd(v.total.cost / 30)} per day on average</span>
              : <Delta now={v.total.cost} before={v.prev.cost} what={range === "today" ? "whole of yesterday" : "7 days before"} />} />
          <Kpi icon={Zap} label="Output tokens" value={compact(v.total.out)} title={v.total.out.toLocaleString()}
            foot={<span>{plural(v.total.n, "API call")}</span>} />
          <Kpi icon={DatabaseZap} label="Input from the cache" value={pct(v.total.input ? v.total.cr / v.total.input : 0)}
            foot={<span>of {compact(v.total.input)} input tokens</span>} />
          <Kpi icon={Gauge} label="Highest 5-hour plan use" value={v.busiest ? pct(v.busiest.l.utilization / 100) : "—"}
            foot={v.busiest
              ? <><AgentChip agent={v.busiest.agent} />{v.busiest.l.resets_at && <span title={absFmt.format(new Date(v.busiest.l.resets_at))}>resets in {untilLong(v.busiest.l.resets_at)}</span>}</>
              : <span>No plan limits reported</span>} />

          {/* Plan limits: what each subscription allows right now, independent of the range. */}
          <Card className="col-span-12 min-w-0">
            <CardHeader>
              <CardTitle>Plan limits</CardTitle>
              <span className="text-caption text-faint">Now, as Claude's /usage shows them; checked every 5&nbsp;min</span>
            </CardHeader>
            <CardContent className="grid gap-4 [grid-template-columns:repeat(auto-fill,minmax(min(100%,340px),1fr))]">
              {data.agents.map((a) => (
                <section key={a.agent} className="flex flex-col gap-2 rounded-md border border-line p-3" aria-label={`Plan limits of ${a.agent}`}>
                  <div className="flex flex-wrap items-center gap-2">
                    <AgentChip agent={a.agent} />
                    {a.plan?.subscriptionType && <Badge tone="neutral">{PLAN[a.plan.subscriptionType] || a.plan.subscriptionType}</Badge>}
                    <span className="min-w-0 flex-1 truncate text-caption text-faint" title={a.identity?.email}>{a.identity?.email}</span>
                  </div>
                  <Limits a={a} />
                  {a.limitsAt > 0 && <span className="text-caption text-faint" title={absFmt.format(new Date(a.limitsAt * 1000))}>Checked {rel(new Date(a.limitsAt * 1000))} ago</span>}
                </section>
              ))}
            </CardContent>
          </Card>

          <Card className="col-span-12 flex min-w-0 flex-col lg:col-span-8 lg:h-[360px]">
            <CardHeader>
              <CardTitle>{chartTitle}</CardTitle>
              <span className="text-caption text-faint tabular-nums">{fmt(v.buckets.reduce((s, b) => s + Object.values(b.values).reduce((x, y) => x + y, 0), 0))} {DURING[range]}</span>
              <span className="flex-1" />
              <Button variant="ghost" size="sm" onClick={() => setAsTable((x) => !x)} aria-pressed={asTable}>
                {asTable ? <><ChartColumn />View as chart</> : <><Table2 />View as table</>}
              </Button>
            </CardHeader>
            <CardContent className="flex min-h-0 flex-1 flex-col gap-2">
              <Legend agents={v.agents} />
              {asTable
                ? <ChartTable buckets={v.buckets} agents={v.agents} fmt={fmt} caption={chartTitle} />
                : <StackedColumns buckets={v.buckets} agents={v.agents} fmt={fmt} tick={tick}
                    summary={`${chartTitle}, stacked by agent. Highest: ${fmt(Math.max(0, ...v.buckets.map((b) => Object.values(b.values).reduce((x, y) => x + y, 0))))}. Use the arrow keys to read each ${range === "today" ? "hour" : "day"}, or view as table.`} />}
            </CardContent>
          </Card>

          <Card className="col-span-12 flex min-w-0 flex-col lg:col-span-4 lg:h-[360px]">
            <CardHeader><CardTitle>By model</CardTitle><span className="text-caption text-faint">{RANGES[range]}</span></CardHeader>
            <CardContent className="min-h-0 flex-1 overflow-y-auto">
              {v.models.length === 0
                ? <p className="m-0 py-8 text-center text-table text-muted">No API calls in this range.</p>
                : <BarRows rows={v.models} fmt={fmt}
                    sub={(r) => metric === "cost"
                      ? `${compact(r.t.out)} out · ${compact(r.t.input)} in · ${pct(r.t.input ? r.t.cr / r.t.input : 0)} cached`
                      : `${usd(r.t.cost)} · ${compact(r.t.input)} in · ${plural(r.t.n, "call")}`} />}
            </CardContent>
          </Card>

          <Card className="col-span-12 min-w-0">
            <CardHeader><CardTitle>Accounts</CardTitle><span className="text-caption text-faint">Tokens {DURING[range]}</span></CardHeader>
            <Table>
              <thead><tr>
                <TableHead>Agent</TableHead><TableHead>Account</TableHead>
                <TableHead className="text-right">Sessions</TableHead><TableHead className="text-right">Output</TableHead>
                <TableHead className="text-right">Input</TableHead>
                <TableHead className="text-right"><span className="inline-flex items-center gap-0.5">Cache<HelpPopover label="About the cache column">Share of the input read from the prompt cache.</HelpPopover></span></TableHead><TableHead className="text-right">Cost</TableHead>
              </tr></thead>
              <tbody>
                {v.agents.map((name) => {
                  const a = data.agents.find((x) => x.agent === name) || {};
                  const t = v.byAgent[name];
                  const plan = a.plan?.subscriptionType;
                  return (
                    <TableRow key={name} className="cursor-default">
                      <TableCell><AgentChip agent={name} /></TableCell>
                      <TableCell>
                        <span className="flex flex-col">
                          <span className="truncate">{a.identity?.email || a.identity?.label || "—"}</span>
                          <span className="flex items-center gap-1.5 text-caption text-faint">
                            {plan ? <Badge tone="neutral">{PLAN[plan] || plan}</Badge> : null}
                            {a.connected === false && <span>last report {rel(a.updated)} ago</span>}
                          </span>
                        </span>
                      </TableCell>
                      <TableCell className="text-right tabular-nums">{(t.sessions || 0).toLocaleString()}</TableCell>
                      <TableCell className="text-right tabular-nums" title={t.out.toLocaleString()}>{compact(t.out)}</TableCell>
                      <TableCell className="text-right tabular-nums" title={t.input.toLocaleString()}>{compact(t.input)}</TableCell>
                      <TableCell className="text-right tabular-nums">{cacheShare(t) == null ? "—" : pct(cacheShare(t))}</TableCell>
                      <TableCell className="text-right font-medium tabular-nums" title={usdExact(t.cost)}>{usd(t.cost)}</TableCell>
                    </TableRow>
                  );
                })}
              </tbody>
            </Table>
          </Card>

          <Comparisons list={v.tasks.comparisons} during={DURING[range]} />

          {/* Team tasks: the sessions of each phei task together, and what a done task costs. */}
          {(v.tasks.tasks.length > 0 || data.tasksError) && (
            <Card className="col-span-12 min-w-0">
              <CardHeader>
                <CardTitle>Team tasks</CardTitle>
                <span className="text-caption text-faint">{plural(v.tasks.tasks.length, "task")} with API calls {DURING[range]}</span>
              </CardHeader>
              <CardContent className="flex flex-col gap-3">
                <dl className="m-0 grid grid-cols-2 gap-3 sm:grid-cols-4">
                  <div><dt className="text-caption text-muted">Cost per done task</dt>
                    <dd className="m-0 text-table font-medium tabular-nums">{v.tasks.perDone == null ? "—" : usd(v.tasks.perDone)}</dd></div>
                  <div title="Done and failed tasks together, divided by the done ones"><dt className="text-caption text-muted">With the failed ones</dt>
                    <dd className="m-0 text-table font-medium tabular-nums">{v.tasks.perDoneAll == null ? "—" : usd(v.tasks.perDoneAll)}</dd></div>
                  <div><dt className="text-caption text-muted">Spent on failed tasks</dt>
                    <dd className="m-0 text-table font-medium tabular-nums">{usd(v.tasks.failedCost)} <span className="text-caption font-normal text-faint">{plural(v.tasks.failed, "task")}</span></dd></div>
                  <div><dt className="text-caption text-muted">Done of finished</dt>
                    <dd className="m-0 text-table font-medium tabular-nums">{v.tasks.doneRate == null ? "—" : pct(v.tasks.doneRate)} <span className="text-caption font-normal text-faint">{v.tasks.done} of {v.tasks.done + v.tasks.failed}{v.tasks.open > 0 ? `, ${v.tasks.open} still open` : ""}</span></dd></div>
                </dl>
                {(v.tasks.byTier.some((r) => r.tier !== "default") || v.tasks.escalated > 0) && (
                  <div className="flex flex-col gap-1">
                    <span className="text-caption text-muted">
                      By model tier · {plural(v.tasks.escalated, "task")} tried again a tier up{v.tasks.escalationRate != null && ` (${pct(v.tasks.escalationRate)} of the tasks)`}
                    </span>
                    <Table aria-label="Team tasks by model tier">
                      <thead><tr>
                        <TableHead>Tier</TableHead><TableHead className="text-right">Tasks</TableHead>
                        <TableHead className="text-right">Done of finished</TableHead><TableHead className="text-right">Cost per done task</TableHead>
                      </tr></thead>
                      <tbody>
                        {v.tasks.byTier.map((r) => (
                          <TableRow key={r.tier} className="cursor-default">
                            <TableCell className="capitalize">{r.tier}</TableCell>
                            <TableCell className="text-right tabular-nums">{r.tasks}</TableCell>
                            <TableCell className="text-right tabular-nums">{r.doneRate == null ? "—" : `${pct(r.doneRate)} (${r.done} of ${r.done + r.failed})`}</TableCell>
                            <TableCell className="text-right tabular-nums">{r.perDone == null ? "—" : usd(r.perDone)}</TableCell>
                          </TableRow>
                        ))}
                      </tbody>
                    </Table>
                  </div>
                )}
                {data.tasksError && <p className="m-0 text-caption text-warning">Task titles and states are missing: {data.tasksError}.</p>}
              </CardContent>
              {v.tasks.tasks.length > 0 && (
                <>
                  <Table>
                    <thead><tr>
                      <TableHead>Task</TableHead><TableHead>State</TableHead><TableHead>Agents</TableHead>
                      <TableHead className="text-right">Sessions</TableHead><TableHead className="text-right">Calls</TableHead>
                      <TableHead className="text-right">Output</TableHead><TableHead className="text-right">Cache</TableHead><TableHead className="text-right">Cost</TableHead>
                    </tr></thead>
                    <tbody>
                      {(allTasks ? v.tasks.tasks : v.tasks.tasks.slice(0, 10)).map((t) => {
                        const st = taskStatus(t.status);
                        return (
                          <TableRow key={t.id} className="cursor-default">
                            <TableCell className="max-w-[360px]">
                              <span className="block truncate" title={t.title || t.id}>{t.title || "Task phei no longer has"}</span>
                              <span className="block text-data text-faint" translate="no">{t.team ? `${t.team} · ` : ""}{t.id}{t.tier !== "default" ? ` · ${t.tier} tier` : ""}{t.escalatedFrom ? ` · retry of ${t.escalatedFrom}` : ""}{t.attempts > 1 ? ` · ${t.attempts} attempts` : ""}{t.budget > 0 ? ` · ${budgetWords(t)}` : ""}</span>
                            </TableCell>
                            <TableCell><Badge tone={st.tone}>{st.word}</Badge></TableCell>
                            <TableCell><span className="flex flex-wrap gap-1">{t.agents.map((a) => <AgentChip key={a} agent={a} />)}</span></TableCell>
                            <TableCell className="text-right tabular-nums">{t.sessions}</TableCell>
                            <TableCell className="text-right tabular-nums">{t.t.n.toLocaleString()}</TableCell>
                            <TableCell className="text-right tabular-nums" title={t.t.out.toLocaleString()}>{compact(t.t.out)}</TableCell>
                            <TableCell className="text-right tabular-nums">{pct(t.t.input ? t.t.cr / t.t.input : 0)}</TableCell>
                            <TableCell className="text-right font-medium tabular-nums" title={usdExact(t.t.cost)}>{usd(t.t.cost)}</TableCell>
                          </TableRow>
                        );
                      })}
                    </tbody>
                  </Table>
                  {v.tasks.tasks.length > 10 && (
                    <div className="px-4 py-3">
                      <Button variant="ghost" size="sm" onClick={() => setAllTasks((x) => !x)}>
                        {allTasks ? "Show the top 10" : `Show all ${v.tasks.tasks.length}`}
                      </Button>
                    </div>
                  )}
                </>
              )}
            </Card>
          )}

          <Card className="col-span-12 min-w-0">
            <CardHeader>
              <CardTitle>Sessions by {metric === "cost" ? "cost" : "output"}</CardTitle>
              <span className="text-caption text-faint">{plural(v.sessions.length, "session")} with API calls {DURING[range]}</span>
            </CardHeader>
            {v.sessions.length === 0 ? <p className="m-0 px-4 pb-6 text-table text-muted">No sessions in this range.</p> : (
              <>
                <Table>
                  <thead><tr>
                    <TableHead>Agent</TableHead><TableHead>Session</TableHead><TableHead>Project</TableHead><TableHead>Model</TableHead>
                    <TableHead>Last active</TableHead><TableHead className="text-right">Calls</TableHead><TableHead className="text-right">Output</TableHead>
                    <TableHead className="text-right">Cache</TableHead><TableHead className="text-right">Cost</TableHead>
                  </tr></thead>
                  <tbody>
                    {(allSessions ? v.sessions : v.sessions.slice(0, 10)).map((s) => (
                      <TableRow key={`${s.agent}/${s.id}`} className="cursor-default">
                        <TableCell><AgentChip agent={s.agent} /></TableCell>
                        <TableCell className="max-w-[320px]">
                          <span className="block truncate" title={s.title || s.id}>{s.title || "Untitled session"}</span>
                          <span className="block text-data text-faint" translate="no">{s.id.slice(0, 8)}</span>
                        </TableCell>
                        <TableCell className="max-w-[220px] truncate text-data text-muted" translate="no" title={s.cwd}>{s.cwd ? shortPath(s.cwd) : "—"}</TableCell>
                        <TableCell className="whitespace-nowrap">{s.model || "—"}</TableCell>
                        <TableCell className="whitespace-nowrap" title={absFmt.format(new Date(Math.min(s.last * 1000, Date.now())))}>{rel(new Date(Math.min(s.last * 1000, Date.now())))} ago</TableCell>
                        <TableCell className="text-right tabular-nums">{s.t.n.toLocaleString()}</TableCell>
                        <TableCell className="text-right tabular-nums" title={s.t.out.toLocaleString()}>{compact(s.t.out)}</TableCell>
                        <TableCell className="text-right tabular-nums">
                          {lowCache(s, v.byAgent)
                            ? <Popover>
                                <PopoverTrigger className="touch-hit cursor-pointer rounded-sm border-0 bg-transparent p-0 text-warning underline decoration-dotted underline-offset-2">{pct(cacheShare(s.t))} low</PopoverTrigger>
                                <PopoverContent variant="help" aria-label="Why the cache share is low" className="text-left">
                                  <p className="m-0 text-pretty">Far below {s.agent}’s usual {pct(cacheShare(v.byAgent[s.agent]))}: something changed the start of its prompt while it ran, such as the MCP servers, the managed instructions or skills, so its prompt was paid for again.</p>
                                </PopoverContent>
                              </Popover>
                            : pct(s.t.input ? s.t.cr / s.t.input : 0)}
                        </TableCell>
                        <TableCell className="text-right font-medium tabular-nums" title={usdExact(s.t.cost)}>{usd(s.t.cost)}</TableCell>
                      </TableRow>
                    ))}
                  </tbody>
                </Table>
                {v.sessions.length > 10 && (
                  <div className="px-4 py-3">
                    <Button variant="ghost" size="sm" onClick={() => setAllSessions((x) => !x)}>
                      {allSessions ? "Show the top 10" : `Show all ${v.sessions.length}`}
                    </Button>
                  </div>
                )}
              </>
            )}
          </Card>

          <p className="col-span-12 m-0 flex items-start gap-1.5 text-caption text-faint text-pretty">
            <Info className="mt-px size-3.5 shrink-0" aria-hidden />
            <span>
              Cost is what the same tokens would cost through the Claude API at the list prices of {data.pricesAsOf}, with cache writes and reads at their own rates and fast mode at its premium.
              Subscription plans are billed at a flat rate; this is not an invoice. Tokens come from the Claude Code transcripts in each agent, for the last {data.days.length} days.
              A team task's cost is that of the sessions that worked on it in the range; its state comes from phei.
              {data.unpriced?.length > 0 && <> No price is known for {data.unpriced.join(", ")}: its tokens count, its cost does not.</>}
            </span>
          </p>
        </div>
      )}
    </main>
  );
}

function Limits({ a }) {
  const entries = Object.entries(a.limits || {}).sort(([x], [y]) => (x === "five_hour" ? -1 : y === "five_hour" ? 1 : x.localeCompare(y)));
  if (!entries.length) {
    return <p className="m-0 text-caption text-faint">{a.limitsError ? `Not available: ${a.limitsError}. Log in again from stackctl, Accounts.` : "Not reported yet: the agent's relay sends them within 5 minutes of starting."}</p>;
  }
  return (
    <ul className="m-0 flex list-none flex-col gap-2.5 p-0">
      {entries.map(([k, l]) => {
        const reset = l.resets_at ? new Date(l.resets_at) : null;
        return (
          <li key={k} className="flex flex-col gap-1">
            <div className="flex items-baseline justify-between gap-2 text-table">
              <span className="text-fg">{limitName(k)}</span>
              <span className="tabular-nums font-medium text-fg">{pct(l.utilization / 100)}</span>
            </div>
            <Meter value={l.utilization} label={`${limitName(k)} limit`} />
            <span className="text-caption text-faint" title={reset ? absFmt.format(reset) : undefined}>
              {reset && reset > new Date() ? `Resets in ${untilLong(reset)}` : k === "five_hour" && !l.utilization ? "No window running" : "Resets soon"}
            </span>
          </li>
        );
      })}
    </ul>
  );
}

// The KPI tiles and the two charts, at their height (dateo LoadingStates).
function UsageSkeleton() {
  return (
    <div className="grid grid-cols-12 gap-4">
      {[0, 1, 2, 3].map((i) => <Skeleton key={i} className="col-span-6 h-[118px] rounded-lg lg:col-span-3" />)}
      <Skeleton className="col-span-12 h-[360px] rounded-lg lg:col-span-8" />
      <Skeleton className="col-span-12 h-[360px] rounded-lg lg:col-span-4" />
    </div>
  );
}
