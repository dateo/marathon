import { useCallback, useEffect, useState } from "react";
import { ArrowRightLeft, Check, FlaskConical, Undo2, X } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Segment, SegmentedControl } from "@/components/ui/toggle-group";
import { Button } from "@/components/ui/button";
import { ErrorLine, toast } from "@/components/common";
import { api, SignedOut } from "@/lib/api";
import { rel } from "@/lib/format";

// The team tuner's suggestions (broker tuner.go, suggestions.go): cheaper
// tiers, trials on real tasks, ends of trials and spawn seats, from the
// numbers of every team on the playbook, and moves of a task off an agent
// near its 5-hour limit. An admin applies or dismisses them; an applied
// change can be undone while nobody changed the playbook since (a move
// cannot: its first session handed over and ended).

const TYPE = {
  tier: { tone: "success", word: "Cheaper tier" },
  trial: { tone: "info", word: "Trial" },
  end_trial: { tone: "warning", word: "End trial" },
  seats: { tone: "neutral", word: "Seats" },
  move: { tone: "warning", word: "Usage pressure" },
};

const APPLY = {
  trial: { icon: FlaskConical, word: "Start trial" },
  move: { icon: ArrowRightLeft, word: "Move task" },
};

const STATE = { applied: "Applied", dismissed: "Dismissed", undone: "Undone" };

// Tuning modes (broker autotune.go): only an admin switches them.
const MODES = { off: "Off", suggest: "Suggest", auto: "Automatic" };
const MODE_HELP = {
  off: "No suggestions for this team.",
  suggest: "An admin decides on each suggestion.",
  auto: "Tier, trial and seat changes apply by themselves, one a day per playbook, once every team on it is automatic; moves still wait for you. A tier that does not hold up on its next 8 tasks is undone.",
};
const WATCH = { watching: "watching its next 8 tasks", held: "held up on its next 8 tasks", undone: "undone: did not hold up" };

function Suggestion({ s, admin, busy, onAct }) {
  const t = TYPE[s.type] || { tone: "neutral", word: s.type };
  const { icon: Icon, word } = APPLY[s.type] || { icon: Check, word: "Apply" };
  return (
    <li data-suggestion={s.id} className="flex min-w-0 flex-col gap-1.5 rounded-md border border-line p-3">
      <div className="flex flex-wrap items-center gap-2">
        <Badge tone={t.tone}>{t.word}</Badge>
        {s.saving > 0 && <span className="text-caption text-muted">saves about {Math.round(s.saving * 100)} %</span>}
      </div>
      <p className="m-0 text-table font-medium">{s.title}</p>
      <p className="m-0 text-caption text-muted">{s.why}</p>
      {admin && (
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="primary" disabled={busy} onClick={() => onAct(s, "apply")}>
            <Icon />{word}
          </Button>
          <Button size="sm" variant="ghost" disabled={busy} onClick={() => onAct(s, "dismiss")}><X />Dismiss</Button>
        </div>
      )}
    </li>
  );
}

export function TeamTuning({ team, admin = false, onSignedOut, onChanged }) {
  const [data, setData] = useState(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const load = useCallback((signal) => {
    setError("");
    return api(`/api/teams/${encodeURIComponent(team)}/suggestions`, undefined, undefined, signal)
      .then((d) => setData(d))
      .catch((e) => {
        if (e.name === "AbortError") return;
        if (e instanceof SignedOut) onSignedOut?.(); else setError(e.message);
      });
  }, [team, onSignedOut]);
  useEffect(() => {
    const ctl = new AbortController();
    load(ctl.signal);
    return () => ctl.abort();
  }, [load]);

  const act = async (s, action) => {
    setBusy(true); setError("");
    try {
      await api(`/api/teams/suggestions/${s.id}/${action}`, {});
      toast(action === "apply" ? (s.type === "move" ? `Moved. ${s.after?.move?.from || "The old session"} hands over and ends.` : `Applied: ${s.title}`)
        : action === "undo" ? `Undone: ${s.title}` : "Dismissed for two weeks.");
      await load();
      if (action !== "dismiss") onChanged?.();
    } catch (e) {
      if (e instanceof SignedOut) onSignedOut?.(); else setError(e.message);
    } finally { setBusy(false); }
  };

  const setMode = async (mode) => {
    if (!mode || mode === data?.mode) return;
    setBusy(true); setError("");
    try {
      await api(`/api/teams/${encodeURIComponent(team)}/tuning`, { mode }, "PUT");
      toast(`Tuning: ${MODES[mode]}.`);
      await load();
    } catch (e) {
      if (e instanceof SignedOut) onSignedOut?.(); else setError(e.message);
    } finally { setBusy(false); }
  };

  const open = data?.open || [], decided = data?.decided || [];
  const mode = data?.mode || "suggest";
  return (
    <section aria-label="Suggestions" className="flex min-w-0 flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <h3 className="m-0 text-label">Suggestions</h3>
        {data?.tuned && <span className="text-caption text-faint">looked {rel(data.tuned)} ago</span>}
        <span className="flex-1" />
        {admin
          ? <SegmentedControl aria-label="Tuning mode" value={mode} onValueChange={setMode} disabled={busy}>
            {Object.entries(MODES).map(([k, v]) => <Segment key={k} value={k}>{v}</Segment>)}
          </SegmentedControl>
          : <span className="text-caption text-muted">Tuning: {MODES[mode]}</span>}
      </div>
      {data && <p className="m-0 text-caption text-muted">{MODE_HELP[mode]}</p>}
      {(error || data?.error) && <ErrorLine>{error || data.error}</ErrorLine>}
      {data && mode !== "off" && open.length === 0 && (
        <p className="m-0 text-table text-muted">
          Nothing to suggest. The tuner needs {data.playbook ? "8 tasks of a kind on a tier, from all teams on the playbook," : "a playbook for tier suggestions, and"} a week of spawns for seats.
        </p>
      )}
      {open.length > 0 && (
        <ul className="m-0 flex list-none flex-col gap-2 p-0">
          {open.map((s) => <Suggestion key={s.id} s={s} admin={admin} busy={busy} onAct={act} />)}
        </ul>
      )}
      {decided.length > 0 && (
        <details>
          <summary className="cursor-pointer text-caption text-muted">Applied and dismissed ({decided.length})</summary>
          <ul className="m-0 mt-2 flex list-none flex-col gap-1.5 p-0">
            {decided.map((s) => (
              <li key={s.id} data-decided={s.id} className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-table">
                <span className="text-caption text-muted">{STATE[s.state] || s.state} {rel(s.decided)} ago{s.by === "tuner" ? " by the tuner" : s.by ? ` by ${s.by}` : ""}</span>
                <span className="min-w-0">{s.title}</span>
                {WATCH[s.watch] && <Badge tone={s.watch === "undone" ? "danger" : s.watch === "held" ? "success" : "info"}>{WATCH[s.watch]}</Badge>}
                {admin && s.state === "applied" && s.type !== "move" && (
                  <Button size="sm" variant="ghost" disabled={busy} onClick={() => act(s, "undo")}><Undo2 />Undo</Button>
                )}
              </li>
            ))}
          </ul>
        </details>
      )}
    </section>
  );
}
