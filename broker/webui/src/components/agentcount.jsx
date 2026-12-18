import { useCallback, useEffect, useState } from "react";
import { Bot, Cpu, LoaderCircle, Minus, Plus } from "lucide-react";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { ErrorLine, Why, toast } from "@/components/common";
import { api, SignedOut } from "@/lib/api";
import { saveEnv } from "@/pages/Settings";

// How many agents run (admins): AGENT_COUNT (claude-1 … claude-N) and
// LOCAL_AGENT_COUNT (claude-local-1 … claude-local-M) in .env. A change is
// saved through the host worker and applied at once (scripts/up.sh), which
// writes compose.agents.yaml and starts or removes the agent. A removed agent's
// volumes stay: adding it back finds its login and sessions.

export const KINDS = [
  { key: "AGENT_COUNT", fallback: 2, name: (n) => `claude-${n}`, label: "Agents", icon: Bot,
    note: "On Anthropic; each logs in with its own Claude account." },
  { key: "LOCAL_AGENT_COUNT", fallback: 1, name: (n) => `claude-local-${n}`, label: "Local-model agents", icon: Cpu,
    note: "On your model server, with no route out of the stack." },
];

// countOf reads a count from the .env report: the value, an older
// COMPOSE_PROFILES=instances-N for the agents, else the default.
export function countOf(rows, kind) {
  const row = rows.find((r) => r.key === kind.key);
  if (row && !row.missing && /^\d+$/.test(row.value || "")) return Number(row.value);
  const old = /^instances-(\d+)$/.exec(rows.find((r) => r.key === "COMPOSE_PROFILES")?.value || "");
  return kind.key === "AGENT_COUNT" && old ? Number(old[1]) : kind.fallback;
}

export function AgentCountCard({ disabled, why, sessionsOf, onSignedOut }) {
  const [rows, setRows] = useState(null);
  const [failure, setFailure] = useState("");
  const [busy, setBusy] = useState("");
  const [ask, setAsk] = useState(null); // the kind whose last agent would go

  const fail = useCallback((e) => { if (e instanceof SignedOut) onSignedOut(); else setFailure(e.message || "no answer"); }, [onSignedOut]);
  useEffect(() => { api("/api/env").then((d) => setRows(d?.env?.rows || [])).catch(fail); }, [fail]);

  const change = async (kind, delta) => {
    const n = countOf(rows, kind);
    setBusy(kind.key); setFailure(""); setAsk(null);
    try {
      await saveEnv({ [kind.key]: String(n + delta) });
      setRows((rs) => [...rs.filter((r) => r.key !== kind.key), { key: kind.key, value: String(n + delta) }]);
      toast(delta > 0 ? `Adding ${kind.name(n + 1)}…` : `Removing ${kind.name(n)}…`);
      const j = await api("/api/containers/action", { action: "apply" });
      location.hash = `#/containers/job/${j.id}`;
    } catch (e) { fail(e); } finally { setBusy(""); }
  };

  return (
    <Card className="min-w-0">
      <CardHeader><CardTitle>Agents</CardTitle><span className="text-caption text-faint">Adding or removing one applies the configuration</span></CardHeader>
      <div className="flex flex-col gap-3 px-4 pb-4">
        {failure && <ErrorLine>{failure}</ErrorLine>}
        {why && <Why id="agents-why">Adding and removing are off. {why}.</Why>}
        {!rows && !failure && <p className="m-0 text-table text-muted">Asking the host…</p>}
        {rows && KINDS.map((kind) => {
          const n = countOf(rows, kind);
          const Icon = kind.icon;
          const running = n > 0 ? sessionsOf?.(kind.name(n)) || 0 : 0;
          return (
            <div key={kind.key} className="flex flex-col gap-2 border-t border-line pt-3 first:border-0 first:pt-0" data-kind={kind.key}>
              <div className="flex flex-wrap items-center gap-3">
                <Icon className="size-4 text-muted" aria-hidden />
                <div className="min-w-0 flex-1">
                  <div className="text-table font-medium">{kind.label}: <span className="text-data">{n}</span></div>
                  <div className="text-caption text-faint">{n ? `${kind.name(1)} … ${kind.name(n)}` : "none"} · {kind.note}</div>
                </div>
                <Button type="button" size="sm" variant="ghost" disabled={disabled || !!busy || n === 0} aria-describedby={why ? "agents-why" : undefined}
                  aria-label={n ? `Remove ${kind.name(n)}` : `Remove an agent (${kind.label})`} onClick={() => setAsk(kind)}>
                  <Minus />Remove
                </Button>
                <Button type="button" size="sm" disabled={disabled || !!busy || n >= 64} aria-describedby={why ? "agents-why" : undefined}
                  aria-label={`Add ${kind.name(n + 1)}`} onClick={() => change(kind, 1)}>
                  {busy === kind.key ? <LoaderCircle className="animate-spin" /> : <Plus />}Add
                </Button>
              </div>
              {ask === kind && (
                <div role="alertdialog" aria-label={`Remove ${kind.name(n)}?`} className="flex flex-wrap items-center gap-2 rounded-md border border-line p-3 text-table">
                  <span className="min-w-0 flex-1">
                    Remove <b translate="no">{kind.name(n)}</b>? Its container goes; its login and sessions stay in its volumes for when you add it back.
                    {running > 0 && <> <b className="text-danger">{running === 1 ? "1 session runs" : `${running} sessions run`}</b> there and end{running === 1 ? "s" : ""}.</>}
                  </span>
                  <Button type="button" size="sm" variant="danger" onClick={() => change(kind, -1)}>Remove {kind.name(n)}</Button>
                  <Button type="button" size="sm" variant="ghost" onClick={() => setAsk(null)}>Cancel</Button>
                </div>
              )}
            </div>
          );
        })}
      </div>
    </Card>
  );
}
