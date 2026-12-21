import { useCallback, useEffect, useState } from "react";
import { ArrowLeft, ExternalLink, FileCode2, Library, RefreshCw, Trash2 } from "lucide-react";
import { Card, CardHeader, CardTitle, CardContent } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { ConfirmDialog } from "@/components/ui/dialog";
import { AgentChip, EmptyState, ErrorLine, Why, toast, useTick } from "@/components/common";
import { api, SignedOut } from "@/lib/api";
import { useEvent } from "@/lib/events";
import { absFmt, plural, rel } from "@/lib/format";
import { ACTION_WORD, COPY_STATE, accounts, bytes, copyState, filterArtifacts } from "@/lib/artifacts";

// Artifacts: marathon's artifact library. Every agent's relay reports the
// claude.ai artifacts its account publishes, edits or reads; the broker keeps
// a copy (broker/artifacts.go), so everyone signed in here, and every agent
// (list_library_artifacts), sees the artifacts of all accounts without
// sharing each one on claude.ai. The copy opens in a sandboxed frame from
// its own grant URL. Changing an artifact still works only in its account.

function CopyBadge({ a }) {
  const s = COPY_STATE[copyState(a)];
  return <Badge tone={s.tone} title={s.hint}>{s.word}</Badge>;
}

function Row({ a }) {
  return (
    <a href={`#/artifacts/${encodeURIComponent(a.slug)}`} data-row data-slug={a.slug}
      className="flex flex-col gap-1 rounded-lg border border-line bg-surface px-4 py-3 text-fg no-underline hover:border-brand">
      <span className="flex flex-wrap items-center gap-2">
        <span className="min-w-0 flex-1 truncate font-medium" data-title>{a.title || a.slug}</span>
        <CopyBadge a={a} />
      </span>
      <span className="flex flex-wrap items-center gap-x-3 gap-y-1 text-caption text-muted">
        <span data-account>{a.account || "unknown account"}</span>
        <span>via {a.agent}</span>
        <span title={absFmt.format(new Date(a.updated))}>{rel(a.updated)}</span>
        {a.files?.length > 1 && <span>{plural(a.files.length, "file")}</span>}
      </span>
    </a>
  );
}

function Import({ agents, onSignedOut }) {
  const [ask, setAsk] = useState(null);
  const [busy, setBusy] = useState("");
  const [failed, setFailed] = useState("");
  const start = async (agent) => {
    setAsk(null);
    setBusy(agent); setFailed("");
    try {
      await api("/api/artifacts/import", { agent });
      toast(`${agent} is reading its account's artifacts in a new session; they appear here as it goes.`);
    } catch (e) {
      if (e instanceof SignedOut) onSignedOut(); else setFailed(`${agent} could not start the session: ${String(e.message || "no answer").replace(/\.$/, "")}.`);
    } finally { setBusy(""); }
  };
  if (!agents.length) return null;
  return (
    <Card>
      <CardHeader><CardTitle>Add older artifacts</CardTitle></CardHeader>
      <CardContent className="flex flex-col gap-3">
        <p className="m-0 text-table text-muted">
          New artifacts come in by themselves. Those made before need one look: the agent starts a session that reads its account&apos;s artifacts.
          It costs that account some tokens and changes nothing on claude.ai.
        </p>
        <ul className="m-0 flex list-none flex-col gap-2 p-0">
          {agents.map((g) => (
            <li key={g.agent} data-agent={g.agent} className="flex flex-wrap items-center gap-2 text-table">
              <AgentChip agent={g.agent} />
              <span className="min-w-0 flex-1 truncate text-muted">{g.account || "not signed in"}</span>
              <Button size="sm" disabled={!g.ready || !!busy} onClick={() => setAsk(g)} aria-describedby={g.ready ? undefined : `why-${g.agent}`}>
                {busy === g.agent ? "Starting…" : "Add its artifacts"}
              </Button>
              {!g.ready && <Why id={`why-${g.agent}`} className="basis-full">The agent image is too old to report artifacts: recreate the agent once.</Why>}
            </li>
          ))}
        </ul>
        {failed && <ErrorLine>{failed}</ErrorLine>}
      </CardContent>
      <ConfirmDialog open={!!ask} title={`Read ${ask?.account || ask?.agent || ""}'s artifacts?`} action="Start the session"
        onConfirm={() => start(ask.agent)} onCancel={() => setAsk(null)}>
        {ask?.agent} starts a session that lists its account&apos;s artifacts and reads each once. That uses tokens of that account;
        nothing is published, shared or deleted.
      </ConfirmDialog>
    </Card>
  );
}

function Detail({ slug, admin, onSignedOut }) {
  const [data, setData] = useState(null);
  const [error, setError] = useState("");
  const [forget, setForget] = useState(false);
  const [failed, setFailed] = useState("");
  const load = useCallback(async () => {
    try { setData(await api(`/api/artifacts/${encodeURIComponent(slug)}`)); setError(""); } catch (e) {
      if (e instanceof SignedOut) onSignedOut(); else setError(e.message || "no answer");
    }
  }, [slug, onSignedOut]);
  useEffect(() => { setData(null); load(); }, [load]);
  useEvent("artifacts", load, 1000);

  const remove = async () => {
    setForget(false); setFailed("");
    try {
      await api(`/api/artifacts/${encodeURIComponent(slug)}`, undefined, "DELETE");
      toast("The local copy is gone; the artifact on claude.ai stays as it is.");
      location.hash = "#/artifacts";
    } catch (e) {
      if (e instanceof SignedOut) onSignedOut(); else setFailed(`The local copy could not be removed: ${String(e.message || "no answer").replace(/\.$/, "")}.`);
    }
  };

  const a = data?.artifact;
  return (
    <main id="main" className="mx-auto flex w-full max-w-[1400px] flex-col gap-4 p-3 sm:p-6">
      <a href="#/artifacts" className="flex items-center gap-1 self-start text-table"><ArrowLeft className="size-4" aria-hidden />All artifacts</a>
      {error && <ErrorLine>{error}</ErrorLine>}
      {failed && <ErrorLine>{failed}</ErrorLine>}
      {!a && !error && <p className="m-0 text-table text-muted">Loading…</p>}
      {a && (
        <>
          <header className="flex flex-wrap items-end gap-x-6 gap-y-3">
            <div className="min-w-[min(100%,22rem)] flex-1">
              <div className="flex flex-wrap items-center gap-2"><h1 className="m-0 text-page-title" data-title>{a.title || a.slug}</h1><CopyBadge a={a} /></div>
              <p className="m-0 text-table text-muted">
                {a.account || "unknown account"} · last {a.history?.at(-1) ? ACTION_WORD[a.history.at(-1).action] || a.history.at(-1).action : "seen"} by {a.agent}{" "}
                <span title={absFmt.format(new Date(a.updated))}>{rel(a.updated)}</span>
                {a.contentVersion && <> · copy of version <code className="text-data">{a.contentVersion}</code></>}
              </p>
            </div>
            <div className="flex flex-wrap gap-2">
              {a.url && <Button asChild><a href={a.url} target="_blank" rel="noreferrer"><ExternalLink />On claude.ai</a></Button>}
              {data.view && <Button asChild><a href={data.view} target="_blank" rel="noreferrer"><FileCode2 />Open the copy</a></Button>}
              {admin && <Button variant="danger" onClick={() => setForget(true)}><Trash2 />Remove the copy</Button>}
            </div>
          </header>
          <p className="m-0 text-caption text-muted">
            The link to claude.ai opens only for accounts the artifact is shared with. To change it, ask an agent of {a.account || "its account"}; another
            account can publish its own copy.
          </p>
          {data.view ? (
            <iframe title={a.title || a.slug} src={data.view} sandbox="allow-scripts allow-popups allow-forms"
              referrerPolicy="no-referrer" className="h-[75dvh] w-full rounded-lg border border-line bg-figure-ground" />
          ) : (
            <EmptyState icon={Library} title="No page yet">
              marathon knows this artifact from a list but has not seen its page. An agent of {a.account || "its account"} can read it, or use Add its artifacts.
            </EmptyState>
          )}
          <div className="grid gap-4 md:grid-cols-2">
            <Card>
              <CardHeader><CardTitle>Files</CardTitle></CardHeader>
              <CardContent>
                <ul className="m-0 flex list-none flex-col gap-1 p-0 text-table">
                  {(a.files || []).map((f) => <li key={f.path} className="flex gap-2"><code className="min-w-0 flex-1 truncate text-data">{f.path}</code><span className="text-muted">{bytes(f.bytes)}</span></li>)}
                  {!a.files?.length && <li className="text-muted">none</li>}
                </ul>
              </CardContent>
            </Card>
            <Card>
              <CardHeader><CardTitle>History</CardTitle></CardHeader>
              <CardContent>
                <ol className="m-0 flex list-none flex-col gap-1 p-0 text-table" data-history>
                  {[...(a.history || [])].reverse().map((h, i) => (
                    <li key={i} className="flex flex-wrap gap-x-2">
                      <span className="font-medium">{ACTION_WORD[h.action] || h.action}</span>
                      <span className="text-muted">by {h.agent}{h.account ? ` (${h.account})` : ""}</span>
                      {h.version && <code className="text-data text-muted">{h.version}</code>}
                      <span className="text-muted" title={absFmt.format(new Date(h.at))}>{rel(h.at)}</span>
                    </li>
                  ))}
                </ol>
              </CardContent>
            </Card>
          </div>
          <ConfirmDialog open={forget} title="Remove the local copy?" action="Remove" tone="danger" onConfirm={remove} onCancel={() => setForget(false)}>
            marathon forgets its copy of {a.title || a.slug}. The artifact on claude.ai stays as it is, and the copy comes back when an agent of its account touches it again.
          </ConfirmDialog>
        </>
      )}
    </main>
  );
}

export function ArtifactsPage({ slug, admin, onSignedOut }) {
  const [data, setData] = useState(null);
  const [error, setError] = useState("");
  const [q, setQ] = useState("");
  useTick();
  const load = useCallback(async () => {
    try { setData(await api("/api/artifacts")); setError(""); } catch (e) {
      if (e instanceof SignedOut) onSignedOut(); else setError(e.message || "no answer");
    }
  }, [onSignedOut]);
  useEffect(() => { if (!slug) load(); }, [load, slug]);
  useEvent("artifacts", () => { if (!slug) load(); }, 1000);

  if (slug) return <Detail slug={slug} admin={admin} onSignedOut={onSignedOut} />;

  const all = data?.artifacts || [];
  const shown = filterArtifacts(all, q);
  const accts = accounts(all);
  return (
    <main id="main" className="mx-auto flex w-full max-w-[1200px] flex-col gap-4 p-3 sm:p-6">
      <header className="flex flex-wrap items-end gap-x-6 gap-y-3">
        <div className="min-w-[min(100%,22rem)] flex-1">
          <h1 className="m-0 text-page-title">Artifacts</h1>
          <p className="m-0 text-table text-muted">
            The claude.ai artifacts of every account in this stack, for everyone here and every agent, without sharing each one.
            {data && <> {plural(all.length, "artifact")} from {plural(accts.length, "account")}.</>}
          </p>
        </div>
        <Button onClick={load}><RefreshCw />Refresh</Button>
      </header>

      {error && <ErrorLine>{error}</ErrorLine>}

      {data && all.length > 0 && (
        <Input type="search" aria-label="Filter artifacts" placeholder="Filter by title, account or agent" value={q} onChange={(e) => setQ(e.target.value)} className="max-w-md" />
      )}
      {!data && !error && <p className="m-0 text-table text-muted">Loading…</p>}
      {data && all.length === 0 && (
        <EmptyState icon={Library} title="No artifacts yet">
          They appear here when an agent publishes, edits or reads an artifact on claude.ai. Older ones: Add its artifacts, below.
        </EmptyState>
      )}
      {data && all.length > 0 && shown.length === 0 && <p className="m-0 text-table text-muted">No artifact matches “{q}”.</p>}
      <div className="flex flex-col gap-2" data-list>
        {shown.map((a) => <Row key={a.slug} a={a} />)}
      </div>

      {data && <Import agents={data.agents || []} onSignedOut={onSignedOut} />}
    </main>
  );
}
