import { useCallback, useEffect, useState } from "react";
import { LoaderCircle, Pencil, Plug, Plus, RefreshCw, Trash2 } from "lucide-react";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Tip } from "@/components/ui/tooltip";
import { Table, TableHead, TableRow, TableCell } from "@/components/ui/table";
import { ConfirmDialog } from "@/components/ui/dialog";
import { Field, Input, Textarea } from "@/components/ui/input";
import { RadioGroup, RadioItem, CheckItem } from "@/components/ui/choice";
import { RegionState, RefreshFailed, regionStatus } from "@/components/ui/region-state";
import { AgentChip, EmptyState, ErrorLine, Why, toast, useTick } from "@/components/common";
import { SidePanel } from "@/components/panel";
import { api, SignedOut, sleep } from "@/lib/api";
import { compact, rel, plural } from "@/lib/format";

// MCP servers: the stack list (config/mcp-servers.json on the host, written by
// the host worker) and every agent's status for each server, as each agent's
// relay checks it with `claude mcp list`. Servers an agent added itself are
// listed separately and can be removed there.

const STATUS = {
  connected: { tone: "success", word: "Connected" },
  needs_auth: { tone: "warning", word: "Needs authentication" },
  failed: { tone: "danger", word: "Failed" },
  pending: { tone: "neutral", word: "Pending approval" },
  disabled: { tone: "neutral", word: "Disabled" },
  unknown: { tone: "neutral", word: "Unknown" },
  missing: { tone: "neutral", word: "Not applied yet" },
  off: { tone: "neutral", word: "Off" },
};
const target = (c = {}) => c.url || [c.command, ...(c.args || [])].filter(Boolean).join(" ");
const TYPES = { http: "HTTP", sse: "SSE", stdio: "stdio" };

function useMCP(onSignedOut) {
  const [data, setData] = useState(null);
  const [error, setError] = useState("");
  const [fast, setFast] = useState(0); // poll quickly until this time (after a change or a check)
  const load = useCallback(async () => {
    try { setData(await api("/api/mcp")); setError(""); } catch (e) {
      if (e instanceof SignedOut) onSignedOut(); else setError(e.message || "no answer");
    }
  }, [onSignedOut]);
  useEffect(() => { load(); }, [load]);
  useEffect(() => {
    const t = setInterval(load, Date.now() < fast ? 2000 : 10000);
    return () => clearInterval(t);
  }, [load, fast]);
  return { data, error, reload: load, hurry: () => setFast(Date.now() + 30000) };
}

function StatusBadge({ s }) {
  const st = STATUS[s?.status] || STATUS.unknown;
  return <Badge tone={st.tone} title={s?.detail || st.word}>{st.word}</Badge>;
}

// One server's status in every agent that gets the stack list: a fenced-in
// local-model agent does not (local-net, phei only), so it would show every
// server missing; one with LOCAL_AGENT_ACCESS=shared does (managed).
function statusOf(agents, name, enabled) {
  return agents.filter((a) => !a.local || a.managed).map((a) => {
    const s = (a.servers || []).find((x) => x.name === name);
    return { agent: a.agent, s: s || { status: enabled ? "missing" : "off" } };
  });
}

// toolSize: a stack server's tools and the size of their definitions, as any
// agent's relay measured them (HTTP servers only), or null (#111).
export function toolSize(agents, name) {
  let best = null;
  for (const a of agents) {
    const s = (a.servers || []).find((x) => x.name === name);
    if (s?.toolBytes > 0 && (!best || s.toolBytes > best.bytes)) best = { tools: s.tools || 0, bytes: s.toolBytes };
  }
  return best;
}

// About 4 bytes of JSON per token.
const toolTokens = (bytes) => Math.round(bytes / 4);

function ToolSize({ size }) {
  if (!size) return <span className="text-caption text-faint" title="Measured for connected HTTP servers only">—</span>;
  const tok = toolTokens(size.bytes);
  return (
    <span className="whitespace-nowrap tabular-nums" title={`${size.bytes.toLocaleString()} bytes of tool definitions, about ${tok.toLocaleString()} tokens when a session loads them all (tool search off, or alwaysLoad)`}>
      {size.tools} tools · ≈{compact(tok)} tokens
    </span>
  );
}

function AgentStatuses({ rows }) {
  if (!rows.length) return <span className="text-caption text-faint">No status reported</span>;
  return (
    <span className="flex flex-wrap gap-x-3 gap-y-1">
      {rows.map(({ agent, s }) => (
        <span key={agent} className="inline-flex items-center gap-1.5"><AgentChip agent={agent} /><StatusBadge s={s} /></span>
      ))}
    </span>
  );
}

const pairsText = (m, sep) => Object.entries(m || {}).map(([k, v]) => `${k}${sep}${v}`).join("\n");
function parsePairs(text, sep) {
  const out = {};
  for (const line of text.split(/\n|;/).map((l) => l.trim()).filter(Boolean)) {
    const i = line.indexOf(sep);
    if (i <= 0) throw new Error(`“${line}” is not “Name${sep.trim()} value”.`);
    out[line.slice(0, i).trim()] = line.slice(i + sep.length).trim();
  }
  return Object.keys(out).length ? out : undefined;
}

function ServerForm({ server, names, onCancel, onSave, saving }) {
  const c = server?.config || {};
  const [v, setV] = useState({
    name: server?.name || "", description: server?.description || "", enabled: server ? server.enabled : true,
    type: c.type || "http", url: c.url || "", headers: pairsText(c.headers, ": "),
    command: c.command || "", args: (c.args || []).join("\n"), env: pairsText(c.env, "="),
  });
  const [err, setErr] = useState("");
  const set = (k) => (e) => setV({ ...v, [k]: e?.target ? e.target.value : e });
  const submit = (e) => {
    e.preventDefault();
    setErr("");
    try {
      if (!/^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/.test(v.name)) throw new Error("The name may use letters, digits, “-”, “_” and “.”, up to 64 characters.");
      if (names.includes(v.name)) throw new Error("Another server already has this name.");
      const config = { type: v.type };
      if (v.type === "stdio") {
        if (!v.command.trim()) throw new Error("A command is required.");
        config.command = v.command.trim();
        const args = v.args.split("\n").map((a) => a.trim()).filter(Boolean);
        if (args.length) config.args = args;
        const env = parsePairs(v.env, "=");
        if (env) config.env = env;
      } else {
        if (!v.url.trim()) throw new Error("A URL is required.");
        config.url = v.url.trim();
        const headers = parsePairs(v.headers, ":");
        if (headers) config.headers = headers;
      }
      onSave({ name: v.name, description: v.description.trim() || undefined, enabled: v.enabled, config });
    } catch (x) { setErr(x.message); }
  };
  return (
    <SidePanel title={server ? `Edit ${server.name}` : "Add an MCP server"} onClose={onCancel}
      head={<Badge tone="info">All agents</Badge>}
      foot={<>
        <Button variant="primary" type="submit" form="mcp-form" disabled={saving}>{saving && <LoaderCircle className="animate-spin" />}Save for all agents</Button>
        <Button type="button" onClick={onCancel}>Cancel</Button>
      </>}>
      <form id="mcp-form" onSubmit={submit} className="flex flex-col gap-4">
        <p className="m-0 text-table text-muted">
          Saved to <code className="text-data">config/mcp-servers.json</code>; every agent applies it within seconds.
          <code className="text-data">{" ${VAR}"}</code> is filled from the agent's environment, so secrets stay in <code className="text-data">.env</code>;
          <code className="text-data">{" {{agent}}"}</code> becomes the agent's name.
        </p>
        <Field label="Name" htmlFor="mcp-name"><Input id="mcp-name" value={v.name} onChange={set("name")} required translate="no" /></Field>
        <Field label="Description" htmlFor="mcp-desc"><Input id="mcp-desc" value={v.description} onChange={set("description")} /></Field>
        <Field label="Type">
          <RadioGroup value={v.type} onValueChange={set("type")} className="gap-x-5 sm:flex-row sm:flex-wrap">
            <RadioItem id="t-http" value="http" label="HTTP" />
            <RadioItem id="t-sse" value="sse" label="SSE" />
            <RadioItem id="t-stdio" value="stdio" label="stdio (a command in each agent)" />
          </RadioGroup>
        </Field>
        {v.type === "stdio" ? <>
          <Field label="Command" htmlFor="mcp-cmd"><Input id="mcp-cmd" value={v.command} onChange={set("command")} placeholder="chrome-devtools-mcp" translate="no" /></Field>
          <Field label="Arguments" htmlFor="mcp-args" help="One per line."><Textarea id="mcp-args" value={v.args} onChange={set("args")} translate="no" /></Field>
          <Field label="Environment" htmlFor="mcp-env" help="NAME=value, one per line."><Textarea id="mcp-env" value={v.env} onChange={set("env")} placeholder="API_URL=${SOME_URL}" translate="no" /></Field>
        </> : <>
          <Field label="URL" htmlFor="mcp-url"><Input id="mcp-url" value={v.url} onChange={set("url")} placeholder="http://service:8000/mcp or ${SOME_URL}" translate="no" /></Field>
          <Field label="Headers" htmlFor="mcp-headers" help="Name: value, one per line."><Textarea id="mcp-headers" value={v.headers} onChange={set("headers")} placeholder={"Authorization: Bearer ${MCP_GATEWAY_KEY}"} translate="no" /></Field>
        </>}
        <CheckItem id="mcp-enabled" checked={v.enabled} onCheckedChange={(x) => setV({ ...v, enabled: !!x })} label="Enabled in every agent" />
        {err && <ErrorLine>{err}</ErrorLine>}
      </form>
    </SidePanel>
  );
}

export function MCPPage({ onSignedOut }) {
  useTick(15000);
  const { data, error, reload, hurry } = useMCP(onSignedOut);
  const [edit, setEdit] = useState(null); // { server } or { server: null } for a new one
  const [ask, setAsk] = useState(null); // { kind: "delete" | "remove", ... }
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState("");

  const config = data?.config;
  const servers = config?.servers || [];
  const agents = data?.agents || [];
  const worker = data?.worker;
  const own = agents.flatMap((a) => (a.servers || []).filter((s) => s.source !== "stack").map((s) => ({ ...s, agent: a.agent })));

  // Writes the new list through the host worker and waits for its result.
  const save = async (list, done) => {
    setSaving(true); setFailure("");
    try {
      const j = await api("/api/mcp/save", { servers: list, hash: config?.hash || "" });
      let state = "";
      for (let i = 0; i < 50 && state !== "done"; i++) {
        await sleep(600);
        const r = await api(`/api/containers/job?id=${j.id}`);
        state = r.job.state;
        if (state === "failed") throw new Error(r.job.error || "The host worker could not save the list.");
      }
      if (state !== "done") throw new Error("The host worker did not confirm the save within 30 seconds. Check the Containers page.");
      toast("Saved. The agents apply it within seconds.");
      done?.();
      hurry(); reload();
    } catch (e) {
      if (e instanceof SignedOut) { onSignedOut(); return; }
      setFailure(e.message);
    } finally { setSaving(false); }
  };
  const check = async () => {
    try {
      const r = await api("/api/mcp/check", {});
      toast(r.asked?.length ? `Checking ${r.asked.join(", ")}…` : "No agent can check its MCP servers yet: the agent images are too old.");
      hurry();
    } catch (e) { if (e instanceof SignedOut) onSignedOut(); else setFailure(e.message); }
  };
  const removeOwn = async ({ agent, name }) => {
    try { await api("/api/mcp/remove", { agent, name }); toast(`Removed ${name} from ${agent}.`); hurry(); reload(); }
    catch (e) { if (e instanceof SignedOut) onSignedOut(); else setFailure(e.message); }
  };

  const canEdit = worker && config && !config.error;
  const why = !worker ? "No host worker is connected" : !config ? "The host worker has not reported the list yet" : config.error || undefined;
  const lastCheck = agents.reduce((t, a) => Math.max(t, a.checkedAt || 0), 0);

  return (
    <main id="main" className={`mx-auto flex w-full max-w-[1600px] flex-col gap-4 p-3 sm:p-6`}>
      <header className="flex flex-wrap items-end gap-x-6 gap-y-3">
        <div className="min-w-[min(100%,22rem)] flex-1">
          <h1 className="m-0 text-page-title">MCP servers</h1>
          <p className="m-0 text-table text-muted">
            {!data ? ""
              : <>{plural(servers.length, "server")} in <code className="text-data">config/mcp-servers.json</code>, applied to every agent.
                {lastCheck ? <> Last checked {rel(new Date(lastCheck * 1000))} ago.</> : null}</>}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button onClick={check}><RefreshCw />Check now</Button>
          <Button variant="primary" onClick={() => setEdit({ server: null })} disabled={!canEdit} aria-describedby={!canEdit ? "mcp-why" : undefined}><Plus />Add server</Button>
          {!canEdit && <Why id="mcp-why" className="basis-full text-right">Changes are off. {why}.</Why>}
        </div>
      </header>

      {failure && <div className="flex"><ErrorLine>{failure}</ErrorLine></div>}
      <RefreshFailed error={data && error} />
      {data && !worker && <ErrorLine>No host worker is connected, so the list cannot be changed from here. Keep stackctl open on the host, or run <code className="text-data">make serve-install</code>.</ErrorLine>}
      {config?.error && <ErrorLine>{config.error}</ErrorLine>}
      {data?.olderRelays?.length > 0 && <ErrorLine>{data.olderRelays.join(", ")}: the agent image is too old to apply the list or report MCP status. Rebuild the agent image once.</ErrorLine>}
      {/* Local-model agents never get the stack list (local-net, phei only): nothing to recreate. */}
      {agents.filter((a) => !a.managed && !a.local).map((a) => <ErrorLine key={a.agent}>{a.agent} does not see the stack list yet: recreate the agent once (<code className="text-data">make up</code>).</ErrorLine>)}
      {agents.filter((a) => a.syncError).map((a) => <ErrorLine key={`s${a.agent}`}>{a.agent} could not apply everything: {a.syncError}</ErrorLine>)}

      <Card className="min-w-0">
        <CardHeader><CardTitle>Stack servers</CardTitle><span className="text-caption text-faint">The same in every agent</span></CardHeader>
        <p className="m-0 px-4 pb-2 text-caption text-muted">
          Claude Code loads MCP tool definitions on demand (tool search, its default): a session starts with the tool names
          only and keeps its first tool list, so a change here does not reset running sessions' prompt cache. Changes reach
          the sessions started afterwards. <strong className="font-medium">Tools</strong> is what a server's definitions weigh
          when they are loaded whole: with <code className="text-data">ENABLE_TOOL_SEARCH=false</code>, or a server set to
          <code className="text-data">alwaysLoad</code>, they are part of every request.
        </p>
        {!data ? (
          <RegionState status={regionStatus(data, error)} object="MCP servers" error={error} onRetry={reload} className="mx-4 mb-4" />
        ) : servers.length === 0 ? (
          <EmptyState icon={Plug} title="No MCP servers in the list">Add one; every agent gets it within seconds.</EmptyState>
        ) : (
          <>
            <div className="max-md:hidden">
              <Table>
                <thead><tr>
                  <TableHead>Server</TableHead><TableHead>Type</TableHead><TableHead>Target</TableHead>
                  <TableHead>On</TableHead><TableHead>Tools</TableHead><TableHead>Status per agent</TableHead><TableHead className="text-right">Operations</TableHead>
                </tr></thead>
                <tbody>
                  {servers.map((s, i) => (
                    <TableRow key={s.name} className="cursor-default">
                      <TableCell><span className="block font-medium text-fg" translate="no">{s.name}</span>{s.description && <span className="block text-caption text-muted">{s.description}</span>}</TableCell>
                      <TableCell>{TYPES[s.config?.type] || s.config?.type}</TableCell>
                      <TableCell className="max-w-[340px] truncate text-data" title={target(s.config)} translate="no">{target(s.config)}</TableCell>
                      <TableCell>
                        <CheckItem id={`on-${s.name}`} checked={s.enabled} label={<span className="sr-only">Enabled</span>}
                          onCheckedChange={(x) => canEdit && save(servers.map((y, j) => (j === i ? { ...y, enabled: !!x } : y)))} />
                      </TableCell>
                      <TableCell><ToolSize size={toolSize(agents, s.name)} /></TableCell>
                      <TableCell><AgentStatuses rows={statusOf(agents, s.name, s.enabled)} /></TableCell>
                      <TableCell>
                        <span className="flex justify-end gap-1.5">
                          <Button size="sm" onClick={() => setEdit({ server: s, index: i })} disabled={!canEdit} aria-describedby={!canEdit ? "mcp-why" : undefined}><Pencil />Edit</Button>
                          <Tip label="Delete from the list"><Button size="sm" variant="ghost" aria-label={`Delete ${s.name}`} disabled={!canEdit} aria-describedby={!canEdit ? "mcp-why" : undefined} onClick={() => setAsk({ kind: "delete", index: i, name: s.name })}><Trash2 /></Button></Tip>
                        </span>
                      </TableCell>
                    </TableRow>
                  ))}
                </tbody>
              </Table>
            </div>
            <ul className="m-0 flex list-none flex-col divide-y divide-line p-0 md:hidden">
              {servers.map((s, i) => (
                <li key={s.name} className="flex flex-col gap-2 px-4 py-3">
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <span className="block font-medium text-fg" translate="no">{s.name} <span className="text-caption font-normal text-faint">{TYPES[s.config?.type]}</span></span>
                      {s.description && <span className="block text-caption text-muted">{s.description}</span>}
                    </div>
                    <CheckItem id={`on-m-${s.name}`} checked={s.enabled} label="On"
                      onCheckedChange={(x) => canEdit && save(servers.map((y, j) => (j === i ? { ...y, enabled: !!x } : y)))} />
                  </div>
                  <span className="truncate text-data text-faint" translate="no">{target(s.config)}</span>
                  {toolSize(agents, s.name) && <span className="text-caption text-muted"><ToolSize size={toolSize(agents, s.name)} /></span>}
                  <AgentStatuses rows={statusOf(agents, s.name, s.enabled)} />
                  <span className="flex gap-2">
                    <Button size="sm" onClick={() => setEdit({ server: s, index: i })} disabled={!canEdit}><Pencil />Edit</Button>
                    <Button size="sm" variant="ghost" disabled={!canEdit} onClick={() => setAsk({ kind: "delete", index: i, name: s.name })}><Trash2 />Delete</Button>
                  </span>
                </li>
              ))}
            </ul>
          </>
        )}
      </Card>

      {own.length > 0 && (
        <Card className="min-w-0">
          <CardHeader><CardTitle>Added inside agents</CardTitle><span className="text-caption text-faint">Not part of the stack list</span></CardHeader>
          <Table>
            <thead><tr><TableHead>Agent</TableHead><TableHead>Server</TableHead><TableHead>Source</TableHead><TableHead className="max-md:hidden">Target</TableHead><TableHead>Status</TableHead><TableHead className="text-right"><span className="sr-only">Operations</span></TableHead></tr></thead>
            <tbody>
              {own.map((s) => (
                <TableRow key={`${s.agent}/${s.name}`} className="cursor-default">
                  <TableCell><AgentChip agent={s.agent} /></TableCell>
                  <TableCell className="text-data" translate="no">{s.name}</TableCell>
                  <TableCell className="text-muted">{{ agent: "Added in the agent", plugin: "Plugin", "claude.ai": "claude.ai connector", project: "Project" }[s.source] || s.source}</TableCell>
                  <TableCell className="max-w-[320px] truncate text-data text-faint max-md:hidden" title={s.target} translate="no">{s.target}</TableCell>
                  <TableCell><StatusBadge s={s} /></TableCell>
                  <TableCell className="text-right">
                    {s.source === "agent" && <Button size="sm" variant="ghost" onClick={() => setAsk({ kind: "remove", agent: s.agent, name: s.name })}><Trash2 />Remove</Button>}
                  </TableCell>
                </TableRow>
              ))}
            </tbody>
          </Table>
        </Card>
      )}

      {edit && (
        <ServerForm server={edit.server} saving={saving} onCancel={() => setEdit(null)}
          names={servers.filter((_, i) => i !== edit.index).map((s) => s.name)}
          onSave={(s) => save(edit.server ? servers.map((y, j) => (j === edit.index ? s : y)) : [...servers, s], () => setEdit(null))} />
      )}

      <ConfirmDialog open={!!ask} tone="danger"
        title={ask?.kind === "delete" ? `Delete ${ask?.name} from the list?` : `Remove ${ask?.name} from ${ask?.agent}?`}
        action={ask?.kind === "delete" ? "Delete for all agents" : "Remove"}
        onCancel={() => setAsk(null)}
        onConfirm={() => { const a = ask; setAsk(null); if (a.kind === "delete") save(servers.filter((_, j) => j !== a.index)); else removeOwn(a); }}>
        {ask?.kind === "delete"
          ? <>Every agent drops this server within seconds. Running sessions keep it until they restart.</>
          : <>The server was added inside {ask?.agent}; it is removed from that agent's own configuration.</>}
      </ConfirmDialog>
    </main>
  );
}
