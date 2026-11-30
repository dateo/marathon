import { useCallback, useEffect, useState } from "react";
import { ExternalLink, RadioTower, RefreshCw } from "lucide-react";
import { Card, CardHeader, CardTitle, CardContent } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { EmptyState, ErrorLine } from "@/components/common";
import { api, SignedOut } from "@/lib/api";
import { APPLY, DRIVERS, isExternal } from "@/lib/channels";
import { plural } from "@/lib/format";

// Channels: how phei reaches the user. The channels phei runs now (through the
// broker, GET /api/phei/channels) and, for the others, how to add them in
// phei/channels.yaml and phei/phei.env. Read-only: nothing is written from here.

const CAPS = { buttons: "buttons", freeText: "free text", forms: "forms", threads: "threads", editInPlace: "edits in place", inbound: "answers back", secure: "secure" };

function Reach({ name }) {
  const ext = isExternal(name);
  if (ext === true) return <Badge tone="warning" title="A cloud outside our infrastructure: never for local agents">external cloud</Badge>;
  if (ext === false) return <Badge tone="success">internal</Badge>;
  return <Badge tone="neutral" title="A channel this page does not know yet">unknown</Badge>;
}

function HowTo({ d }) {
  return (
    <details data-testid="howto" data-driver={d.name} className="rounded-lg border border-line bg-surface">
      <summary className="flex cursor-pointer flex-wrap items-center gap-2 px-4 py-3 text-table">
        <span className="font-medium">{d.label}</span><Reach name={d.name} />
      </summary>
      <div className="flex flex-col gap-3 border-t border-line px-4 py-3 text-table">
        <p className="m-0 text-muted">Add to <code className="text-data">phei/channels.yaml</code> (your address and a route included):</p>
        <pre className="m-0 overflow-x-auto rounded-md bg-sunken p-3 text-data">{d.snippet}</pre>
        {d.secrets.length > 0 && (
          <div className="flex flex-col gap-1">
            <p className="m-0 text-muted">Secrets, one line each in <code className="text-data">phei/phei.env</code>:</p>
            <ul className="m-0 flex flex-col gap-0.5 pl-5">
              {d.secrets.map((s) => <li key={s.env}><code className="text-data">{s.env}=…</code> <span className="text-muted">{s.what}</span></li>)}
            </ul>
          </div>
        )}
        {d.note && <p className="m-0 text-muted">{d.note}</p>}
        <a href={d.doc} target="_blank" rel="noreferrer" className="flex items-center gap-1 self-start">phei docs: {d.name}.md<ExternalLink className="size-3.5" aria-hidden /></a>
      </div>
    </details>
  );
}

export function ChannelsPage({ onSignedOut }) {
  const [data, setData] = useState(null);
  const [error, setError] = useState("");
  const load = useCallback(async () => {
    try { setData(await api("/api/phei/channels")); setError(""); } catch (e) {
      if (e instanceof SignedOut) onSignedOut(); else setError(e.message || "no answer");
    }
  }, [onSignedOut]);
  useEffect(() => { load(); }, [load]);

  const channels = data?.channels || [];
  const running = new Set(channels.map((c) => c.name));
  const missing = DRIVERS.filter((d) => !(d.channels || [d.name]).some((c) => running.has(c)));

  return (
    <main id="main" className="mx-auto flex w-full max-w-[1200px] flex-col gap-4 p-3 sm:p-6">
      <header className="flex flex-wrap items-end gap-x-6 gap-y-3">
        <div className="min-w-[min(100%,22rem)] flex-1">
          <h1 className="m-0 text-page-title">Channels</h1>
          <p className="m-0 text-table text-muted">
            How phei reaches you. {data && <>{plural(channels.length, "channel")} running; question mode <code className="text-data">{data.questionMode || "?"}</code>.</>}
          </p>
        </div>
        <Button onClick={load}><RefreshCw />Refresh</Button>
      </header>

      {error && <ErrorLine>{error}</ErrorLine>}

      <Card>
        <CardHeader><CardTitle>Running now</CardTitle></CardHeader>
        <CardContent className="flex flex-col gap-2">
          {!data && !error && <p className="m-0 text-table text-muted">Asking phei…</p>}
          {data && channels.length === 0 && <EmptyState icon={RadioTower} title="No channels">phei runs no channel, not even its inbox.</EmptyState>}
          {channels.map((c) => (
            <div key={c.name} data-row className="flex flex-wrap items-center gap-2 text-table">
              <span data-channel className="font-medium">{c.name}</span><Reach name={c.name} />
              <span className="text-caption text-muted">{Object.keys(CAPS).filter((k) => c.capabilities?.[k]).map((k) => CAPS[k]).join(" · ")}</span>
            </div>
          ))}
        </CardContent>
      </Card>

      {data && missing.length > 0 && (
        <section className="flex flex-col gap-2">
          <h2 className="m-0 text-section">Add a channel</h2>
          <p className="m-0 text-table text-muted">
            Edit <code className="text-data">phei/channels.yaml</code> and <code className="text-data">phei/phei.env</code> in the stack directory (both stay out of git), then apply: <code className="text-data">{APPLY}</code>.
            External clouds are never used for local agents.
          </p>
          {missing.map((d) => <HowTo key={d.name} d={d} />)}
        </section>
      )}
    </main>
  );
}
