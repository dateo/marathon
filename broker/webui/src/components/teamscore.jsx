import { useEffect, useState } from "react";
import { ArrowDownRight, ArrowUpRight } from "lucide-react";
import { Segment, SegmentedControl } from "@/components/ui/toggle-group";
import { ErrorLine } from "@/components/common";
import { api, SignedOut } from "@/lib/api";
import { pct, usd } from "@/lib/format";

// The team scorecard (broker teamscore.go): what the team's finished work
// cost with its leader's own tokens, how long tasks and held questions took,
// and how often a done task had to be redone, over the last 7 or 30 days
// against the period before.

const PERIODS = { 7: "7 days", 30: "30 days" };
const HOLD_WORDS = { answered: "answered by the leader", forwarded: "forwarded to you", timeout: "reached you after the wait",
  restart: "released by a restart", unreachable: "leader unreachable", unknown: "outcome unknown", held: "still with the leader" };

// duration: seconds as "45 s", "12 min", "3.5 h", "2.1 d".
export function duration(s) {
  if (s == null) return "–";
  if (s < 90) return `${Math.round(s)} s`;
  if (s < 90 * 60) return `${Math.round(s / 60)} min`;
  if (s < 36 * 3600) return `${(s / 3600).toFixed(1)} h`;
  return `${(s / 86400).toFixed(1)} d`;
}

// Change of now against before; lower is better unless up is.
function Change({ now, before, up = false }) {
  if (now == null || before == null || before === 0) return <span>no earlier period to compare</span>;
  const d = (now - before) / before;
  if (Math.abs(d) < 0.005) return <span>same as before</span>;
  const Icon = d > 0 ? ArrowUpRight : ArrowDownRight;
  const good = (d > 0) === up;
  return (
    <span className="inline-flex items-center gap-1">
      <Icon className={`size-3.5 ${good ? "text-success" : "text-danger"}`} aria-hidden />
      <span className="tabular-nums">{d > 0 ? "+" : "−"}{pct(Math.abs(d))}</span> vs before
    </span>
  );
}

function Tile({ label, value, foot }) {
  return (
    <div className="flex min-w-0 flex-col gap-1 rounded-md border border-line bg-surface p-3">
      <span className="text-caption text-muted">{label}</span>
      <span className="text-object font-semibold tabular-nums text-fg">{value}</span>
      <span className="text-caption text-faint">{foot}</span>
    </div>
  );
}

function Split({ s }) {
  const total = s.doneCost + s.failedCost + s.leaderCost;
  if (!total) return null;
  const parts = [["Leader", s.leaderCost, "bg-brand"], ["Done tasks", s.doneCost, "bg-success"], ["Failed tasks", s.failedCost, "bg-danger"]];
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <span className="text-caption text-muted">Where the money went ({usd(total)})</span>
      <div className="flex h-3 overflow-hidden rounded-sm bg-subtle" role="img"
        aria-label={parts.map(([l, v]) => `${l} ${pct(v / total)}`).join(", ")}>
        {parts.map(([l, v, c]) => v > 0 && <span key={l} className={c} style={{ width: `${(v / total) * 100}%` }} />)}
      </div>
      <span className="flex flex-wrap gap-x-3 text-caption text-faint">
        {parts.map(([l, v, c]) => <span key={l} className="inline-flex items-center gap-1"><i className={`inline-block size-2 rounded-sm ${c}`} />{l} {pct(v / total)}</span>)}
      </span>
    </div>
  );
}

// checkWords sums up the done tasks whose done_when was run again (TEAM_CHECKS=on).
function checkWords(checks) {
  const c = checks || {}, ran = (c.pass || 0) + (c.fail || 0);
  const parts = [];
  if (ran > 0) parts.push(c.fail ? `${c.fail} of ${ran} checks run again failed` : `All ${ran} checks run again passed`);
  if (c.error) parts.push(`${c.error} could not run`);
  if (c.not_runnable) parts.push(`${c.not_runnable} named no command`);
  return parts.join(", ");
}

// Breakdown: tasks, done and cost per done task by tier or playbook role.
function Breakdown({ caption, head, rows, k }) {
  if (!rows?.length) return null;
  return (
    <table className="w-full border-collapse text-table">
      <caption className="text-left text-caption text-muted">{caption}</caption>
      <thead><tr className="text-caption text-faint"><th className="py-1 text-left font-normal">{head}</th><th className="text-right font-normal">Tasks</th><th className="text-right font-normal">Done</th><th className="text-right font-normal">Per done</th></tr></thead>
      <tbody>{rows.map((t) => (
        <tr key={t[k]} className="border-t border-line"><td className="py-1">{t[k]}</td><td className="text-right tabular-nums">{t.tasks}</td>
          <td className="text-right tabular-nums">{t.done}</td><td className="text-right tabular-nums">{t.perDone == null ? "–" : usd(t.perDone)}</td></tr>))}
      </tbody>
    </table>
  );
}

export function TeamScorecard({ team, onSignedOut }) {
  const [days, setDays] = useState("7");
  const [data, setData] = useState(null);
  const [error, setError] = useState("");
  useEffect(() => {
    const ctl = new AbortController();
    setError("");
    api(`/api/teams/${encodeURIComponent(team)}/score?days=${days}`, undefined, undefined, ctl.signal)
      .then((d) => setData(d))
      .catch((e) => {
        if (e.name === "AbortError") return;
        if (e instanceof SignedOut) onSignedOut?.(); else setError(e.message);
      });
    return () => ctl.abort();
  }, [team, days, onSignedOut]);

  const s = data?.score, p = data?.previous;
  const holds = Object.entries(s?.holds || {}).sort((a, b) => b[1] - a[1]);
  const empty = s && s.done + s.failed + s.cancelled === 0 && holds.length === 0;
  return (
    <section aria-label="Scorecard" className="flex min-w-0 flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <h3 className="m-0 text-label">Scorecard</h3>
        <span className="flex-1" />
        <SegmentedControl aria-label="Period" value={days} onValueChange={(v) => v && setDays(v)}>
          {Object.entries(PERIODS).map(([k, v]) => <Segment key={k} value={k}>{v}</Segment>)}
        </SegmentedControl>
      </div>
      {error && <ErrorLine>{error}</ErrorLine>}
      {data?.error && <p className="m-0 text-caption text-muted">Figures may be stale: {data.error}.</p>}
      {!s && !error && <p className="m-0 text-table text-muted">Loading…</p>}
      {s && !s.history && <p className="m-0 text-caption text-muted">phei doesn't report task times, leader terms or held questions yet: update phei to see them.</p>}
      {empty && <p className="m-0 text-table text-muted">No finished tasks or held questions in the last {PERIODS[days]}.</p>}
      {s && !empty && <>
        <div className="grid grid-cols-2 gap-2 xl:grid-cols-4">
          <Tile label="Cost per done task, leader included" value={s.perDone == null ? "–" : usd(s.perDone)}
            foot={<Change now={s.perDone} before={p?.perDone} />} />
          <Tile label="Done rate" value={s.doneRate == null ? "–" : pct(s.doneRate)}
            foot={<>{s.done} done, {s.failed} failed{s.cancelled ? `, ${s.cancelled} cancelled` : ""}</>} />
          <Tile label="Open to done, median" value={duration(s.leadTime)}
            foot={s.workTime == null ? <Change now={s.leadTime} before={p?.leadTime} /> : <>working {duration(s.workTime)}</>} />
          <Tile label="Question wait, median" value={duration(s.questionWait)}
            foot={<Change now={s.questionWait} before={p?.questionWait} />} />
        </div>
        <Split s={s} />
        <div className="grid gap-3 sm:grid-cols-2">
          <Breakdown caption="By tier" head="Tier" rows={s.byTier} k="tier" />
          <Breakdown caption="By role" head="Role" rows={s.byRole} k="role" />
          <div className="flex flex-col gap-1 text-table">
            <span className="text-caption text-muted">Held questions</span>
            {holds.length === 0 ? <span className="text-muted">None in this period.</span>
              : holds.map(([how, n]) => <span key={how}><span className="tabular-nums">{n}</span> {HOLD_WORDS[how] || how}</span>)}
            <span className="mt-1 text-caption text-muted">Done that held</span>
            <span>{s.done === 0 ? "No done task." : s.rework === 0 ? `All ${s.done} held for 7 days.` : `${s.rework} of ${s.done} redone within 7 days.`}</span>
            {checkWords(s.checks) && <span data-checks>{checkWords(s.checks)}</span>}
          </div>
        </div>
      </>}
    </section>
  );
}
