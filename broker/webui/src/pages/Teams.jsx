import { useCallback, useEffect, useState } from "react";
import { Pencil, Plus, Trash2, Users } from "lucide-react";
import { Card, CardHeader, CardTitle, CardContent } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/dialog";
import { Field, Input } from "@/components/ui/input";
import { CheckItem } from "@/components/ui/choice";
import { AgentChip, EmptyState, ErrorLine, toast } from "@/components/common";
import { SidePanel } from "@/components/panel";
import { api, SignedOut } from "@/lib/api";
import { spawnedTask } from "@/lib/teams";
import { ConversationCard } from "@/components/conversation";

// Teams: phei's teams of the user. Standing teams (made here, from agents)
// can be edited and deleted; a session takes part when it is started for
// the team (Start session on its card, or New session, Team) or added from
// the session rail. Teams the
// agents formed themselves are shown read-only. Below them, the conversation:
// what the agents tell each other through phei (components/conversation.jsx).

function TeamForm({ team, agents, onClose, onSaved, onSignedOut }) {
  const [name, setName] = useState(team?.name || "");
  const [picked, setPicked] = useState(team?.agents || []);
  const [leader, setLeader] = useState(team?.leaderAgent || "");
  const [mode, setMode] = useState(team?.spawn?.mode || "ask");
  const [max, setMax] = useState(String(team?.spawn?.max || 3));
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const known = [...new Set([...agents, ...picked])].sort();
  const toggle = (a, on) => {
    setPicked((p) => (on ? [...p, a].sort() : p.filter((x) => x !== a)));
    if (!on && leader === a) setLeader("");
  };
  const save = async () => {
    setBusy(true); setError("");
    try {
      if (team) {
        const body = {};
        if (name !== team.name) body.name = name;
        if (picked.join() !== (team.agents || []).join()) body.agents = picked;
        if (leader !== (team.leaderAgent || "")) body.leaderAgent = leader;
        if (mode !== (team.spawn?.mode || "ask") || Number(max) !== (team.spawn?.max || 3)) body.spawn = { mode, max: Number(max) };
        await api(`/api/phei/teams/${encodeURIComponent(team.id)}`, body, "PATCH");
      } else {
        await api("/api/phei/teams", { name, agents: picked, leaderAgent: leader });
      }
      toast(team ? `Saved team ${name}.` : `Created team ${name}.`);
      onSaved();
    } catch (e) {
      if (e instanceof SignedOut) onSignedOut(); else setError(e.message);
    } finally { setBusy(false); }
  };
  return (
    <SidePanel title={team ? `Edit ${team.name}` : "New team"} onClose={onClose}
      foot={<>
        <Button variant="primary" onClick={save} disabled={busy || !name || picked.length === 0}>{team ? "Save" : "Create team"}</Button>
        {error && <ErrorLine>{error}</ErrorLine>}
      </>}>
      <Field label="Name" htmlFor="team-name"><Input id="team-name" value={name} onChange={(e) => setName(e.target.value)} placeholder="shop" /></Field>
      <fieldset className="m-0 flex flex-col gap-1.5 border-0 p-0">
        <legend className="mb-1.5 p-0 text-label">Agents</legend>
        {known.map((a) => <CheckItem key={a} id={`team-agent-${a}`} label={a} checked={picked.includes(a)} onCheckedChange={(on) => toggle(a, on)} />)}
      </fieldset>
      <fieldset className="m-0 flex flex-col gap-1.5 border-0 p-0">
        <legend className="mb-1.5 p-0 text-label">Leader (leads whenever it has a session in the team)</legend>
        {["", ...picked].map((a) => (
          <label key={a || "none"} className="flex items-center gap-2 text-body">
            <input type="radio" name="team-leader" value={a} checked={leader === a} onChange={() => setLeader(a)} aria-label={a || "No leader"} />
            {a || "No leader (phei picks one)"}
          </label>
        ))}
      </fieldset>
      {team && <fieldset className="m-0 flex flex-col gap-1.5 border-0 p-0">
        <legend className="mb-1.5 p-0 text-label">The leader starts sessions on the team's agents</legend>
        {[["ask", "Ask me first"], ["free", "Without asking"]].map(([v, label]) => (
          <label key={v} className="flex items-center gap-2 text-body">
            <input type="radio" name="team-spawn" value={v} checked={mode === v} onChange={() => setMode(v)} aria-label={label} />
            {label}
          </label>
        ))}
        <Field label="At most at a time" htmlFor="team-spawn-max">
          <Input id="team-spawn-max" type="number" min={1} max={20} value={max} onChange={(e) => setMax(e.target.value)} />
        </Field>
      </fieldset>}
    </SidePanel>
  );
}

function TeamCard({ view, onEdit, onDelete }) {
  const t = view.team;
  const peer = Object.fromEntries((view.peers || []).map((p) => [p.sessionId, p]));
  const open = (view.tasks || []).filter((k) => k.status === "open" || k.status === "assigned").length;
  const standing = (t.agents || []).length > 0;
  const members = t.members || [];
  const acting = members.find((m) => m.role === "leader");
  return (
    <Card data-team={t.id}>
      <CardHeader className="flex flex-wrap items-center gap-2 border-b border-line">
        <CardTitle className="m-0">{t.name}</CardTitle>
        {standing ? <Badge tone="info">Standing</Badge> : <Badge tone="neutral">formed by its agents</Badge>}
        <span className="flex-1" />
        {standing && <>
          <Button asChild size="sm" variant="primary">
            <a href={`#/teams/new?agent=${encodeURIComponent(t.leaderAgent || t.agents[0])}&team=${encodeURIComponent(t.id)}`}><Plus />Start session</a>
          </Button>
          <Button size="sm" onClick={onEdit}><Pencil />Edit</Button>
          <Button size="sm" variant="ghost" onClick={onDelete}><Trash2 />Delete</Button>
        </>}
      </CardHeader>
      <CardContent className="flex flex-col gap-2 pt-3 text-table">
        {standing && <p className="m-0 flex flex-wrap items-center gap-2">Agents: {t.agents.map((a) => <AgentChip key={a} agent={a} />)}</p>}
        {standing && <p className="m-0">Leader: {t.leaderAgent || "none chosen"}{acting && acting.agent !== t.leaderAgent ? ` (acting: ${acting.agent})` : ""}</p>}
        {standing && t.spawn && <p className="m-0">The leader starts sessions: {t.spawn.mode === "free" ? "without asking" : "after you allow each"}, at most {t.spawn.max} at a time</p>}
        {open > 0 && <p className="m-0">{open} open {open === 1 ? "task" : "tasks"}</p>}
        {members.length === 0
          ? <p className="m-0 text-muted">No session in the team. Start one with Start session.</p>
          : <ul className="m-0 flex list-none flex-col gap-1 p-0">
            {members.map((m) => (
              <li key={m.sessionId} className="flex flex-wrap items-center gap-2">
                <AgentChip agent={m.agent} /><Badge tone={m.role === "leader" ? "success" : "neutral"}>{m.role}</Badge>
                {peer[m.sessionId]?.info?.state && <span className="text-caption text-muted">{peer[m.sessionId].info.state}</span>}
                {spawnedTask(view, m.sessionId) && <Badge tone="info">spawned</Badge>}
                {spawnedTask(view, m.sessionId) && <span className="min-w-0 truncate">{spawnedTask(view, m.sessionId).title}</span>}
                {peer[m.sessionId]?.run?.title && <span className="min-w-0 truncate">{peer[m.sessionId].run.title}</span>}
              </li>
            ))}
          </ul>}
      </CardContent>
    </Card>
  );
}

export function TeamsPage({ activity, onSignedOut }) {
  const [views, setViews] = useState(null);
  const [error, setError] = useState("");
  const [form, setForm] = useState(null); // {team} or {} for new
  const [doomed, setDoomed] = useState(null);
  const load = useCallback(async () => {
    try { setViews(await api("/api/phei/teams")); setError(""); } catch (e) {
      if (e instanceof SignedOut) onSignedOut(); else setError(e.message || "no answer");
    }
  }, [onSignedOut]);
  useEffect(() => {
    load();
    const t = setInterval(load, 10000); // members come and go with their sessions
    return () => clearInterval(t);
  }, [load]);
  const agents = (activity?.agents || []).map((a) => a.agent);
  const remove = async () => {
    const t = doomed; setDoomed(null);
    try { await api(`/api/phei/teams/${encodeURIComponent(t.id)}`, undefined, "DELETE"); toast(`Deleted team ${t.name}.`); load(); }
    catch (e) { if (e instanceof SignedOut) onSignedOut(); else setError(e.message); }
  };
  return (
    <main id="main" className={`mx-auto flex w-full max-w-[1200px] flex-col gap-4 p-3 sm:p-6`}>
      <header className="flex flex-wrap items-end gap-x-6 gap-y-3">
        <div className="min-w-[min(100%,22rem)] flex-1">
          <h1 className="m-0 text-page-title">Teams</h1>
          <p className="m-0 text-table text-muted">Agents that work together through phei: they see each other, hand tasks on, and ask the leader first.</p>
        </div>
        <Button variant="primary" onClick={() => setForm({})}><Plus />New team</Button>
      </header>
      {error && <ErrorLine>{error}</ErrorLine>}
      {!views && !error && <p className="m-0 text-table text-muted" role="status">Asking phei for the teams…</p>}
      {views && views.length === 0 && <EmptyState icon={Users} title="No teams">Make one from your agents with New team.</EmptyState>}
      {(views || []).map((v) => <TeamCard key={v.team.id} view={v} onEdit={() => setForm({ team: v.team })} onDelete={() => setDoomed(v.team)} />)}
      {!error && views && <ConversationCard views={views} onSignedOut={onSignedOut} />}
      {form && <TeamForm team={form.team} agents={agents} onClose={() => setForm(null)} onSaved={() => { setForm(null); load(); }} onSignedOut={onSignedOut} />}
      <ConfirmDialog open={!!doomed} title={`Delete team ${doomed?.name || ""}?`} action="Delete team" tone="danger" onConfirm={remove} onCancel={() => setDoomed(null)}>
        Its sessions leave the team and are told; its open tasks are dropped. The agents keep working on their own.
      </ConfirmDialog>
    </main>
  );
}
