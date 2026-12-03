import { useCallback, useEffect, useState } from "react";
import { Cpu, LoaderCircle, Pencil, Plus, Save, Server, Trash2, X } from "lucide-react";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { AgentChip, ErrorLine, toast } from "@/components/common";
import { api, SignedOut } from "@/lib/api";

// The local agents' models (claude-local-N), served through the broker's /llm
// gateway (broker/llm.go): the model servers (the vLLM from .env and those
// admins add here, keys write-only), the default model and each agent's own
// choice. A change applies to the agent's next request.

export const SERVER_TYPES = [
  { id: "vllm", label: "vLLM", hint: "http://vllm.example.com:8000" },
  { id: "ollama", label: "Ollama", hint: "http://ollama.example.com:11434" },
  { id: "openai", label: "OpenAI-compatible", hint: "http://lmstudio.example.com:1234" },
];
const typeLabel = (t) => SERVER_TYPES.find((x) => x.id === t)?.label || t;

// value and parse: a <select> option for a server and a model.
const value = (server, model) => JSON.stringify([server, model]);
const parse = (v) => { const [server, model] = JSON.parse(v); return { server, model }; };

function ModelOptions({ servers }) {
  return servers.filter((s) => s.models.length > 0).map((s) => (
    <optgroup key={s.id} label={s.name}>
      {s.models.map((m) => (
        <option key={m.id} value={value(s.id, m.id)}>
          {m.id}{m.maxModelLen > 0 ? ` (${m.maxModelLen.toLocaleString("en-US")} tokens)` : ""}
        </option>
      ))}
    </optgroup>
  ));
}

const selectClass = "h-8 min-w-0 max-w-full rounded-md border border-line-strong bg-surface px-2 text-table text-fg pointer-coarse:min-h-11";

function ServerForm({ server, onSave, onCancel, busy }) {
  const [f, setF] = useState({ name: server?.name || "", type: server?.type || "vllm", url: server?.url || "", key: "" });
  const set = (k) => (e) => setF((x) => ({ ...x, [k]: e.target.value }));
  const hint = SERVER_TYPES.find((t) => t.id === f.type)?.hint;
  return (
    <form className="flex flex-col gap-2 rounded-md border border-line p-3" aria-label={server ? `Edit ${server.name}` : "Add a model server"}
      onSubmit={(e) => { e.preventDefault(); onSave({ ...f, id: server?.id || "", keepKey: !!server }); }}>
      <div className="grid gap-2 sm:grid-cols-[1fr_12rem]">
        <label className="flex flex-col gap-1 text-caption text-muted">Name
          <Input value={f.name} onChange={set("name")} required maxLength={60} placeholder="GPU box" />
        </label>
        <label className="flex flex-col gap-1 text-caption text-muted">Type
          <select className={selectClass} value={f.type} onChange={set("type")}>
            {SERVER_TYPES.map((t) => <option key={t.id} value={t.id}>{t.label}</option>)}
          </select>
        </label>
      </div>
      <label className="flex flex-col gap-1 text-caption text-muted">URL
        <Input value={f.url} onChange={set("url")} required placeholder={hint} spellCheck={false} translate="no" className="font-mono text-[12.5px]" />
      </label>
      <label className="flex flex-col gap-1 text-caption text-muted">API key
        <Input type="password" autoComplete="new-password" value={f.key} onChange={set("key")}
          placeholder={server?.hasKey ? "•••••••• (set; leave empty to keep it)" : "none"} />
      </label>
      <p className="m-0 text-caption text-faint">
        {f.type === "openai"
          ? "The broker translates Claude Code's requests to /v1/chat/completions. Tool calls work if the model supports them; thinking does not."
          : "The server answers Claude Code's /v1/messages itself (vLLM; Ollama 0.14 or newer)."}
        {" "}Only servers in your own infrastructure: what a local agent works on goes there. The key stays in the broker.
      </p>
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" size="sm" disabled={!!busy}>{busy ? <LoaderCircle className="animate-spin" /> : <Save />}{server ? "Save" : "Add server"}</Button>
        <Button type="button" variant="ghost" size="sm" onClick={onCancel}><X />Cancel</Button>
      </div>
    </form>
  );
}

// How fast the local models answered, from the gateway's last requests per
// agent (broker llmstats.go): the medians, the reading and writing speed, the
// share of the prompt from the server's prefix cache, and what that suggests.
const sec = (ms) => (ms >= 10000 ? `${Math.round(ms / 1000)} s` : `${(ms / 1000).toFixed(1)} s`);
const num = (n) => Math.round(n).toLocaleString("en-US");

export function speedHints(o) {
  const out = [];
  if (o.requests < 3) return out;
  if (o.cachedShare < 0) out.push("The server does not report cached prompt tokens. Check that vLLM runs with prefix caching (--enable-prefix-caching; on by default in vLLM's V1 engine).");
  else if (o.cachedShare < 0.3) out.push(`Only ${Math.round(o.cachedShare * 100)} % of the prompt comes from the prefix cache: each request reads most of it again. Check prefix caching and that the server has GPU memory left for its cache.`);
  if (o.firstMs > 5000 && o.input > 8000) out.push(`The first token takes ${sec(o.firstMs)} for a prompt of ${num(o.input)} tokens: reading the prompt is the slow part.`);
  if (o.outputPerSec > 0 && o.outputPerSec < 15) out.push(`Writing runs at ${o.outputPerSec.toFixed(1)} tokens/s: a smaller or quantized model (FP8, AWQ), or more GPUs (tensor parallel), helps here.`);
  return out;
}

function SpeedSection({ stats, onRefresh }) {
  return (
    <section aria-label="How fast the local models answer" className="flex flex-col gap-2">
      <div className="flex items-center gap-2">
        <h3 className="m-0 flex-1 text-table font-semibold">How fast they answer</h3>
        <Button size="sm" variant="ghost" onClick={onRefresh}>Refresh</Button>
      </div>
      {stats.length === 0 && <p className="m-0 text-caption text-faint">No requests since the broker started. Numbers show after a local agent has worked.</p>}
      <ul className="m-0 flex list-none flex-col gap-3 p-0">
        {stats.map((o) => (
          <li key={o.agent} className="flex flex-col gap-1 rounded-md border border-line p-3">
            <div className="flex flex-wrap items-center gap-2">
              <AgentChip agent={o.agent} />
              <span className="text-caption text-faint">last {o.requests} requests{o.failed ? `, ${o.failed} failed` : ""}</span>
            </div>
            <dl className="m-0 grid grid-cols-2 gap-x-4 gap-y-1 text-table sm:grid-cols-3">
              <div><dt className="text-caption text-faint">First token</dt><dd className="m-0 tabular-nums">{o.firstMs ? sec(o.firstMs) : "—"}</dd></div>
              <div><dt className="text-caption text-faint">Whole answer</dt><dd className="m-0 tabular-nums">{o.totalMs ? sec(o.totalMs) : "—"}</dd></div>
              <div><dt className="text-caption text-faint">Prompt</dt><dd className="m-0 tabular-nums">{num(o.input)} tokens</dd></div>
              <div><dt className="text-caption text-faint">Reads</dt><dd className="m-0 tabular-nums">{o.promptPerSec ? `${num(o.promptPerSec)} tokens/s` : "—"}</dd></div>
              <div><dt className="text-caption text-faint">Writes</dt><dd className="m-0 tabular-nums">{o.outputPerSec ? `${o.outputPerSec.toFixed(1)} tokens/s` : "—"}</dd></div>
              <div><dt className="text-caption text-faint">From cache</dt><dd className="m-0 tabular-nums">{o.cachedShare < 0 ? "not reported" : `${Math.round(o.cachedShare * 100)} %`}</dd></div>
            </dl>
            {speedHints(o).map((h) => <p key={h} className="m-0 text-caption text-muted">{h}</p>)}
          </li>
        ))}
      </ul>
      <p className="m-0 text-caption text-faint">Medians of each agent's last 50 requests since the broker started; every request is also in the broker's log (first, total, in, cached, out).</p>
    </section>
  );
}

export function ModelsSection({ admin, onSignedOut }) {
  const [data, setData] = useState(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [editing, setEditing] = useState(null); // "new", a server id, or null
  const [removing, setRemoving] = useState("");

  const fail = useCallback((e) => { if (e instanceof SignedOut) onSignedOut(); else setError(e.message); }, [onSignedOut]);
  const load = useCallback(async () => {
    try { setData(await api("/api/llm")); setError(""); } catch (e) { fail(e); }
  }, [fail]);
  useEffect(() => { load(); }, [load]);

  const act = async (key, fn, done) => {
    setBusy(key); setError("");
    try { await fn(); if (done) toast(done); await load(); return true; } catch (e) { fail(e); return false; } finally { setBusy(""); }
  };
  const choose = (agent, v) => act(`choose:${agent}`, () => api("/api/llm/model", v ? { agent, ...parse(v) } : { agent }, "PUT"));
  const saveServer = async (s) => { if (await act("server", () => api("/api/llm/server", s, "PUT"), `Saved ${s.name}.`)) setEditing(null); };
  const removeServer = (s) => act(`remove:${s.id}`, () => api(`/api/llm/server?id=${encodeURIComponent(s.id)}`, undefined, "DELETE"), `Removed ${s.name}.`)
    .then(() => setRemoving(""));

  const servers = data?.servers || [];
  const def = data?.default;
  const agents = data?.agents || [];
  const anyModel = servers.some((s) => s.models.length > 0);
  const nameOf = (id) => servers.find((s) => s.id === id)?.name || id;

  return (
    <Card className="min-w-0">
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Cpu className="size-4" aria-hidden />Local models</CardTitle>
        <span className="text-caption text-faint">The local agents (claude-local-N) run on your own model servers, through the broker.</span>
      </CardHeader>
      <div className="flex flex-col gap-4 p-4 pt-0">
        {error && <ErrorLine>{error}</ErrorLine>}
        {!data && !error && <p className="m-0 text-table text-muted">Asking the broker…</p>}

        <section aria-label="Model servers" className="flex flex-col gap-2">
          <h3 className="m-0 flex items-center gap-2 text-table font-semibold"><Server className="size-4 text-muted" aria-hidden />Model servers</h3>
          {data && servers.length === 0 && (
            <p className="m-0 text-table text-muted">No model server yet. {admin ? "Add one below, or set VLLM_URL and VLLM_API_KEY in .env." : "An admin adds one here, or sets VLLM_URL and VLLM_API_KEY in .env."}</p>
          )}
          <ul className="m-0 flex list-none flex-col divide-y divide-line p-0">
            {servers.map((s) => (
              <li key={s.id} className="flex flex-col gap-1.5 py-2" data-server={s.id}>
                {editing === s.id ? <ServerForm server={s} busy={busy === "server"} onSave={saveServer} onCancel={() => setEditing(null)} /> : (
                  <>
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-medium">{s.name}</span>
                      <Badge tone="neutral">{typeLabel(s.type)}</Badge>
                      {s.fromEnv && <Badge tone="neutral">.env</Badge>}
                      {s.error ? <Badge tone="danger">Not reachable</Badge> : <Badge tone="success">{s.models.length === 1 ? "1 model" : `${s.models.length} models`}</Badge>}
                      <span className="flex-1" />
                      {admin && !s.fromEnv && (
                        <>
                          <Button type="button" size="sm" variant="ghost" aria-label={`Edit ${s.name}`} onClick={() => setEditing(s.id)}><Pencil />Edit</Button>
                          <Button type="button" size="sm" variant="ghost" aria-label={`Remove ${s.name}`} onClick={() => setRemoving(s.id)}><Trash2 />Remove</Button>
                        </>
                      )}
                    </div>
                    <span className="break-all font-mono text-[12.5px] text-faint" translate="no">{s.url}{s.hasKey ? " · key set" : ""}</span>
                    {s.error && <span className="text-caption text-danger">{s.error}</span>}
                    {s.fromEnv && admin && <span className="text-caption text-faint">Changed in .env (VLLM_URL, VLLM_API_KEY), on the Settings page.</span>}
                    {removing === s.id && (
                      <div role="alertdialog" aria-label={`Remove ${s.name}?`} className="flex flex-wrap items-center gap-2 rounded-md border border-line p-3 text-table">
                        <span className="min-w-0 flex-1">Remove <b>{s.name}</b>? Agents that use it go back to the default model.</span>
                        <Button type="button" size="sm" variant="danger" disabled={!!busy} onClick={() => removeServer(s)}>Remove {s.name}</Button>
                        <Button type="button" size="sm" variant="ghost" onClick={() => setRemoving("")}>Cancel</Button>
                      </div>
                    )}
                  </>
                )}
              </li>
            ))}
          </ul>
          {admin && (editing === "new"
            ? <ServerForm busy={busy === "server"} onSave={saveServer} onCancel={() => setEditing(null)} />
            : <div><Button type="button" size="sm" onClick={() => setEditing("new")}><Plus />Add a model server</Button></div>)}
        </section>

        {anyModel && (
          <section aria-label="Models of the local agents" className="flex flex-col gap-2">
            <h3 className="m-0 text-table font-semibold">Which model each local agent uses</h3>
            {def?.stale && <ErrorLine>The default model is no longer served; local agents use {def.model} on {nameOf(def.server)} until you choose.</ErrorLine>}
            <div className="grid grid-cols-[minmax(7rem,auto)_1fr] items-center gap-x-3 gap-y-2">
              <label htmlFor="llm-default" className="text-table font-medium">Default</label>
              <div className="flex min-w-0 flex-wrap items-center gap-2">
                <select id="llm-default" className={selectClass} disabled={!!busy}
                  value={def?.model ? value(def.server, def.model) : ""} onChange={(e) => choose("", e.target.value)}>
                  {!def?.model && <option value="">—</option>}
                  <ModelOptions servers={servers} />
                </select>
                {busy === "choose:" && <LoaderCircle className="size-4 animate-spin text-muted" aria-hidden />}
              </div>
              {agents.map((a) => (
                <div key={a.agent} className="contents">
                  <label htmlFor={`llm-${a.agent}`}><AgentChip agent={a.agent} /></label>
                  <div className="flex min-w-0 flex-wrap items-center gap-2">
                    <select id={`llm-${a.agent}`} className={selectClass} disabled={!!busy}
                      value={a.choice ? value(a.choice.server, a.choice.model) : ""} onChange={(e) => choose(a.agent, e.target.value)}>
                      <option value="">Default{def?.model ? ` (${def.model})` : ""}</option>
                      <ModelOptions servers={servers} />
                    </select>
                    {a.stale && <Badge tone="warning">Gone: uses {a.model}</Badge>}
                    {busy === `choose:${a.agent}` && <LoaderCircle className="size-4 animate-spin text-muted" aria-hidden />}
                  </div>
                </div>
              ))}
            </div>
            {agents.length === 0 && <p className="m-0 text-caption text-faint">No local agent runs; add one in the Agents card.</p>}
            <p className="m-0 text-caption text-faint">The local agents assume a context of 32,768 tokens: serve models with at least that.</p>
          </section>
        )}
        {data?.configured && <SpeedSection stats={data.stats || []} onRefresh={load} />}
      </div>
    </Card>
  );
}
