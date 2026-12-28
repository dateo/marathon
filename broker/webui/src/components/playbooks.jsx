import { useCallback, useEffect, useState } from "react";
import { ArrowDown, ArrowUp, Plus, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/dialog";
import { Field, Input, Select } from "@/components/ui/input";
import { CheckItem } from "@/components/ui/choice";
import { ErrorLine, toast } from "@/components/common";
import { SidePanel } from "@/components/panel";
import { api, SignedOut } from "@/lib/api";
import { KINDS, RISKS, ROLE_TIERS, TIERS, cleanSpec, cloneSpec, newSpec, roleLine, toYaml } from "@/lib/playbook";

// Playbooks: phei keeps them and has the teams started from one follow its
// latest version; the broker keeps those teams' flow in step. Everyone signed
// in sees them; only an admin edits, starts teams and deletes.

const Legend = ({ children }) => <legend className="mb-1.5 p-0 text-label">{children}</legend>;
const Group = ({ children, label }) => <fieldset className="m-0 flex min-w-0 flex-col gap-2 border-0 p-0"><Legend>{label}</Legend>{children}</fieldset>;

function RoleRow({ i, role, agents, onChange, onRemove }) {
  const set = (k, v) => onChange({ ...role, [k]: v });
  const known = [...new Set([...agents, ...(role.agents || [])])].sort();
  return (
    <div className="flex flex-col gap-2 rounded-md border border-line p-2" data-role={role.name}>
      <div className="flex items-end gap-2">
        <Field label="Role" htmlFor={`pb-role-${i}`}><Input id={`pb-role-${i}`} value={role.name} onChange={(e) => set("name", e.target.value)} /></Field>
        <Button variant="ghost" size="icon" aria-label={`Remove role ${role.name}`} onClick={onRemove}><Trash2 /></Button>
      </div>
      <div className="flex flex-wrap gap-x-4 gap-y-1.5">
        {known.map((a) => <CheckItem key={a} id={`pb-role-${i}-${a}`} label={a} checked={(role.agents || []).includes(a)}
          onCheckedChange={(on) => set("agents", on ? [...(role.agents || []), a] : role.agents.filter((x) => x !== a))} />)}
      </div>
      <div className="grid grid-cols-2 gap-2">
        <Field label="Tier" htmlFor={`pb-tier-${i}`}>
          <Select id={`pb-tier-${i}`} value={role.tier || ""} onChange={(e) => set("tier", e.target.value)}>
            {ROLE_TIERS.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
          </Select>
        </Field>
        <Field label="Seats" help="0: one per agent" htmlFor={`pb-seats-${i}`}>
          <Input id={`pb-seats-${i}`} type="number" min={0} max={20} value={role.seats || 0} onChange={(e) => set("seats", e.target.value)} />
        </Field>
      </div>
      <Field label="For (labels, comma-separated)" htmlFor={`pb-for-${i}`}>
        <Input id={`pb-for-${i}`} value={Array.isArray(role.for) ? role.for.join(", ") : role.for || ""} onChange={(e) => set("for", e.target.value)} placeholder="private-data" />
      </Field>
      <CheckItem id={`pb-review-${i}`} label="Reviews the other roles' done tasks" checked={!!role.review} onCheckedChange={(on) => set("review", on)} />
    </div>
  );
}

function RuleRow({ i, n, rule, onChange, onMove, onRemove }) {
  const when = rule.when || {};
  const setWhen = (k, v) => onChange({ ...rule, when: { ...when, [k]: v } });
  return (
    <div className="flex flex-col gap-2 rounded-md border border-line p-2" data-rule={i + 1}>
      <div className="flex items-center gap-2">
        <span className="flex-1 text-caption text-muted">Rule {i + 1}</span>
        <Button variant="ghost" size="icon" aria-label={`Move rule ${i + 1} up`} disabled={i === 0} onClick={() => onMove(-1)}><ArrowUp /></Button>
        <Button variant="ghost" size="icon" aria-label={`Move rule ${i + 1} down`} disabled={i === n - 1} onClick={() => onMove(1)}><ArrowDown /></Button>
        <Button variant="ghost" size="icon" aria-label={`Remove rule ${i + 1}`} onClick={onRemove}><Trash2 /></Button>
      </div>
      <CheckItem id={`pb-otherwise-${i}`} label="Any other task (otherwise)" checked={!!rule.otherwise}
        onCheckedChange={(on) => onChange(on ? { otherwise: true, tier: rule.tier } : { when: {}, tier: rule.tier })} />
      {!rule.otherwise && <div className="grid grid-cols-3 gap-2">
        <Field label="Kind" htmlFor={`pb-kind-${i}`}>
          <Select id={`pb-kind-${i}`} value={when.kind || ""} onChange={(e) => setWhen("kind", e.target.value)}>
            <option value="">any</option>{KINDS.map((k) => <option key={k} value={k}>{k}</option>)}
          </Select>
        </Field>
        <Field label="Risk" htmlFor={`pb-risk-${i}`}>
          <Select id={`pb-risk-${i}`} value={when.risk || ""} onChange={(e) => setWhen("risk", e.target.value)}>
            <option value="">any</option>{RISKS.map((k) => <option key={k} value={k}>{k}</option>)}
          </Select>
        </Field>
        <Field label="Under N files" htmlFor={`pb-files-${i}`}>
          <Input id={`pb-files-${i}`} type="number" min={0} value={when.filesLt || 0} onChange={(e) => setWhen("filesLt", e.target.value)} />
        </Field>
      </div>}
      <Field label="Then the tier" htmlFor={`pb-rtier-${i}`}>
        <Select id={`pb-rtier-${i}`} value={rule.tier} onChange={(e) => onChange({ ...rule, tier: e.target.value })}>
          {TIERS.map((t) => <option key={t} value={t}>{t}</option>)}
        </Select>
      </Field>
    </div>
  );
}

export function PlaybookEditor({ playbook, agents, admin, onClose, onSaved, onSignedOut }) {
  const [name, setName] = useState(playbook?.name || "");
  const [spec, setSpec] = useState(() => cloneSpec(playbook?.spec));
  const [team, setTeam] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [doomed, setDoomed] = useState(false);
  const set = (k, v) => setSpec((s) => ({ ...s, [k]: v }));
  const setAt = (k, i, v) => set(k, spec[k].map((x, j) => (j === i ? v : x)));
  const removeAt = (k, i) => set(k, spec[k].filter((_, j) => j !== i));
  const move = (i, d) => { const r = [...spec.rules]; [r[i], r[i + d]] = [r[i + d], r[i]]; set("rules", r); };
  const fail = (e) => { if (e instanceof SignedOut) onSignedOut(); else setError(e.message); };

  const save = async () => {
    setBusy(true); setError("");
    try {
      const body = { name, version: playbook?.version || 0, spec: cleanSpec(spec) };
      const saved = playbook?.id
        ? await api(`/api/phei/teams/playbooks/${encodeURIComponent(playbook.id)}`, body, "PUT")
        : await api("/api/phei/teams/playbooks", body);
      toast(playbook?.id ? `Saved playbook ${name}; its teams follow it.` : `Created playbook ${name}.`);
      onSaved(saved);
    } catch (e) { fail(e); } finally { setBusy(false); }
  };
  const start = async () => {
    setBusy(true); setError("");
    try {
      await api("/api/phei/teams", { name: team, playbook: playbook.id });
      toast(`Started team ${team} from ${playbook.name}.`);
      onSaved(null);
    } catch (e) { fail(e); } finally { setBusy(false); }
  };
  const remove = async () => {
    setDoomed(false);
    try {
      await api(`/api/phei/teams/playbooks/${encodeURIComponent(playbook.id)}`, undefined, "DELETE");
      toast(`Deleted playbook ${playbook.name}.`);
      onSaved(null);
    } catch (e) { fail(e); }
  };
  const restore = (h) => {
    setName(h.name); setSpec(cloneSpec(h.spec));
    toast(`Loaded version ${h.version}. Save to make it the latest.`);
  };
  const esc = spec.escalate || { afterFailures: 0, path: [] };
  const spawnMode = spec.spawn?.mode || "";

  return (
    <SidePanel title={playbook?.id ? `Playbook ${playbook.name}` : "New playbook"} onClose={onClose}
      foot={admin && <>
        <Button variant="primary" onClick={save} disabled={busy || !name}>{playbook?.id ? "Save" : "Create playbook"}</Button>
        {playbook?.id && <Button variant="danger" onClick={() => setDoomed(true)}>Delete</Button>}
        {error && <ErrorLine>{error}</ErrorLine>}
      </>}>
      <Field label="Name" htmlFor="pb-name"><Input id="pb-name" value={name} onChange={(e) => setName(e.target.value)} placeholder="feature" disabled={!admin} /></Field>
      {playbook?.id && <p className="m-0 text-caption text-muted">Version {playbook.version}. Teams started from it follow every save: their agents, leader, spawn limit and flow.</p>}

      <Group label="Roles (the lead role's agent leads the team)">
        {spec.roles.map((r, i) => <RoleRow key={i} i={i} role={r} agents={agents} onChange={(v) => setAt("roles", i, v)} onRemove={() => removeAt("roles", i)} />)}
        {admin && <Button size="sm" onClick={() => set("roles", [...spec.roles, { name: "", agents: [] }])}><Plus />Add role</Button>}
      </Group>

      <Group label="Rules: the tier for a task of a role on “By the rules” (the first match wins)">
        {(spec.rules || []).map((r, i) => <RuleRow key={i} i={i} n={spec.rules.length} rule={r} onChange={(v) => setAt("rules", i, v)} onMove={(d) => move(i, d)} onRemove={() => removeAt("rules", i)} />)}
        {admin && <Button size="sm" onClick={() => set("rules", [...(spec.rules || []), { when: { kind: "change" }, tier: "small" }])}><Plus />Add rule</Button>}
      </Group>

      <Group label="A failed task is tried again one tier up">
        <Field label="At most (0: never)" htmlFor="pb-esc">
          <Input id="pb-esc" type="number" min={0} max={5} value={esc.afterFailures || 0} onChange={(e) => set("escalate", { ...esc, afterFailures: e.target.value })} />
        </Field>
        <div className="flex flex-wrap gap-x-4 gap-y-1.5">
          {TIERS.map((t) => <CheckItem key={t} id={`pb-path-${t}`} label={t} checked={(esc.path || []).includes(t)}
            onCheckedChange={(on) => set("escalate", { ...esc, path: on ? [...(esc.path || []), t] : esc.path.filter((x) => x !== t) })} />)}
        </div>
      </Group>

      <Group label="How the sessions work">
        <CheckItem id="pb-pstack" label="pstack's poteto-mode" checked={!!spec.flow?.pstack} onCheckedChange={(on) => set("flow", { ...spec.flow, pstack: on })} />
        <CheckItem id="pb-goal" label="Each task as a /goal (until its Done when holds)" checked={!!spec.flow?.goal} onCheckedChange={(on) => set("flow", { ...spec.flow, goal: on })} />
        <Field label="The leader starts sessions" htmlFor="pb-spawn">
          <Select id="pb-spawn" value={spawnMode} onChange={(e) => set("spawn", e.target.value ? { mode: e.target.value, max: spec.spawn?.max || 3 } : undefined)}>
            <option value="">Asking me first, as many as the seats</option>
            <option value="ask">Asking me first, at most …</option>
            <option value="free">Without asking, at most …</option>
          </Select>
        </Field>
        {spawnMode && <Field label="At most at a time" htmlFor="pb-spawn-max">
          <Input id="pb-spawn-max" type="number" min={1} max={20} value={spec.spawn.max} onChange={(e) => set("spawn", { ...spec.spawn, max: e.target.value })} />
        </Field>}
      </Group>

      <details className="rounded-md border border-line p-2">
        <summary className="cursor-pointer text-label">As YAML (read only)</summary>
        <pre className="m-0 mt-2 overflow-x-auto text-caption" data-yaml>{toYaml(name, spec)}</pre>
      </details>

      {playbook?.history?.length > 0 && <details className="rounded-md border border-line p-2">
        <summary className="cursor-pointer text-label">Earlier versions ({playbook.history.length})</summary>
        <ul className="m-0 mt-2 flex list-none flex-col gap-1.5 p-0">
          {[...playbook.history].reverse().map((h) => (
            <li key={h.version} className="flex items-center gap-2 text-table">
              <span className="flex-1">Version {h.version} · {new Date(h.saved).toLocaleString()}</span>
              {admin && <Button size="sm" onClick={() => restore(h)}>Restore</Button>}
            </li>
          ))}
        </ul>
      </details>}

      {admin && playbook?.id && <Group label="Start a team from it">
        <div className="flex items-end gap-2">
          <Field label="Team name" htmlFor="pb-team"><Input id="pb-team" value={team} onChange={(e) => setTeam(e.target.value)} placeholder="shop" /></Field>
          <Button onClick={start} disabled={busy || !team}>Start team</Button>
        </div>
      </Group>}
      <ConfirmDialog open={doomed} title={`Delete playbook ${playbook?.name || ""}?`} action="Delete playbook" tone="danger" onConfirm={remove} onCancel={() => setDoomed(false)}>
        Teams started from it keep its last version and stop following it.
      </ConfirmDialog>
    </SidePanel>
  );
}

// PlaybooksPanel lists the playbooks and opens one in the editor.
export function PlaybooksPanel({ admin, agents, onClose, onTeamsChanged, onSignedOut }) {
  const [list, setList] = useState(null);
  const [open, setOpen] = useState(null); // a playbook, or {} for a new one
  const [error, setError] = useState("");
  const load = useCallback(async () => {
    try { setList(await api("/api/phei/teams/playbooks")); setError(""); } catch (e) {
      if (e instanceof SignedOut) onSignedOut(); else setError(e.message);
    }
  }, [onSignedOut]);
  useEffect(() => { load(); }, [load]);
  const openOne = async (p) => {
    try { setOpen(await api(`/api/phei/teams/playbooks/${encodeURIComponent(p.id)}`)); } catch (e) {
      if (e instanceof SignedOut) onSignedOut(); else setError(e.message);
    }
  };
  if (open) {
    return <PlaybookEditor key={`${open.id || "new"}-${open.version || 0}`} playbook={open.id ? open : null} agents={agents} admin={admin}
      onClose={() => setOpen(null)} onSignedOut={onSignedOut}
      onSaved={(saved) => { setOpen(saved); load(); onTeamsChanged(); }} />;
  }
  return (
    <SidePanel title="Playbooks" onClose={onClose} foot={admin && <Button variant="primary" onClick={() => setOpen({ spec: newSpec() })}><Plus />New playbook</Button>}>
      <p className="m-0 text-table text-muted">A playbook describes a team by its roles. Rules pick the tier for a task, a failed task is tried again one tier up, and a review role checks done work. Teams started from a playbook follow its latest version.</p>
      {error && <ErrorLine>{error}</ErrorLine>}
      {!list && !error && <p className="m-0 text-table text-muted" role="status">Asking phei for the playbooks…</p>}
      {list && list.length === 0 && <p className="m-0 text-table text-muted">No playbooks yet.{admin ? " Make one with New playbook." : ""}</p>}
      {list && list.length > 0 && <ul className="m-0 flex list-none flex-col gap-2 p-0">
        {list.map((p) => (
          <li key={p.id}>
            <button type="button" className="flex w-full flex-col gap-0.5 rounded-md border border-line p-2 text-left hover:bg-hover" onClick={() => openOne(p)}>
              <span className="text-body font-medium">{p.name} <span className="text-caption font-normal text-faint">version {p.version}</span></span>
              {(p.spec.roles || []).map((r) => <span key={r.name} className="text-caption text-muted">{roleLine(r)}</span>)}
            </button>
          </li>
        ))}
      </ul>}
    </SidePanel>
  );
}
