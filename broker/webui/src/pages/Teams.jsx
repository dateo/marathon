import { useCallback, useEffect, useState } from "react";
import { BookOpen, Plus, Users } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/dialog";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Field, Input } from "@/components/ui/input";
import { CheckItem } from "@/components/ui/choice";
import { AgentChip, EmptyState, ErrorLine, toast } from "@/components/common";
import { SidePanel } from "@/components/panel";
import { api, SignedOut } from "@/lib/api";
import { ConversationCard } from "@/components/conversation";
import { TeamBoard } from "@/components/teamboard";
import { PlaybooksPanel } from "@/components/playbooks";

// Teams: phei's teams of the user. Standing teams (made here, from agents)
// can be edited and deleted; a session takes part when it is started for
// the team (Start session on its card, or New session, Team) or added from
// the session rail. Teams the agents formed themselves are shown read-only.
// Each team is a tab with its board (components/teamboard.jsx): its sessions
// as a tree with what each does now, who talks to whom, and its conversation.
// All messages lists the whole conversation (components/conversation.jsx).
// Everyone signed in sees the teams; only an admin changes them (admin, from
// App.jsx; the broker refuses the changes to anyone else).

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

const ALL = "*all";

function TeamTab({ v, value, label }) {
  const members = v?.team.members || [];
  const working = v ? (v.peers || []).filter((p) => p.info?.state === "working").length : 0;
  return (
    <TabsTrigger value={value}>
      {label || v.team.name}
      {v && <span className="text-caption font-normal text-faint">{members.length} {members.length === 1 ? "session" : "sessions"}{working ? `, ${working} working` : ""}</span>}
    </TabsTrigger>
  );
}

// useConversation: the agents' conversation through phei, every 5 s.
function useConversation(on, onSignedOut) {
  const [data, setData] = useState(null);
  const load = useCallback(async () => {
    try { setData(await api("/api/phei/conversation")); } catch (e) { if (e instanceof SignedOut) onSignedOut(); }
  }, [onSignedOut]);
  useEffect(() => {
    if (!on) return undefined;
    load();
    const t = setInterval(load, 5000);
    return () => clearInterval(t);
  }, [on, load]);
  return [data, load];
}

export function TeamsPage({ activity, admin, onSignedOut }) {
  const [views, setViews] = useState(null);
  // The team shown, kept in the page's address (#/teams?team=…).
  const [tab, setTab] = useState(() => new URLSearchParams(location.hash.split("?")[1] || "").get("team") || "");
  const pick = (id) => {
    setTab(id);
    history.replaceState(history.state, "", `#/teams?${new URLSearchParams({ team: id })}`);
  };
  const [error, setError] = useState("");
  const [form, setForm] = useState(null); // {team} or {} for new
  const [doomed, setDoomed] = useState(null);
  const [playbooks, setPlaybooks] = useState(false);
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
  const shownView = tab === ALL ? null : (views || []).find((v) => v.team.id === tab) || (views || [])[0];
  const [conversation, loadConversation] = useConversation(!!shownView, onSignedOut);
  // Makes a member session the team's leader, pinned: it stays leader, whatever its agent.
  const lead = async (sid) => {
    const t = shownView.team;
    try { await api(`/api/phei/teams/${encodeURIComponent(t.id)}/leader`, { session_id: sid, pin: true }); toast(`Made the leader of ${t.name}.`); load(); }
    catch (e) { if (e instanceof SignedOut) onSignedOut(); else setError(e.message); }
  };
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
          <p className="m-0 text-table text-muted">Agents that work together through phei: they see each other, hand tasks on, and ask the leader first.{admin ? "" : " Only an admin can change teams."}</p>
        </div>
        <div className="flex gap-2">
          <Button onClick={() => { setForm(null); setPlaybooks(true); }}><BookOpen />Playbooks</Button>
          {admin && <Button variant="primary" onClick={() => { setPlaybooks(false); setForm({}); }}><Plus />New team</Button>}
        </div>
      </header>
      {error && <ErrorLine>{error}</ErrorLine>}
      {!views && !error && <p className="m-0 text-table text-muted" role="status">Asking phei for the teams…</p>}
      {views && views.length === 0 && <EmptyState icon={Users} title="No teams">{admin ? "Make one from your agents with New team." : "An admin makes them from the agents."}</EmptyState>}
      {views && views.length > 0 && (
        <Tabs value={tab === ALL ? ALL : shownView?.team.id} onValueChange={pick} className="gap-4">
          <TabsList aria-label="Teams">
            {views.map((v) => <TeamTab key={v.team.id} v={v} value={v.team.id} />)}
            <TeamTab label="All messages" value={ALL} />
          </TabsList>
          {shownView && <TabsContent value={shownView.team.id}><TeamBoard key={shownView.team.id} view={shownView} activity={activity} conversation={conversation}
            onReload={() => { loadConversation(); load(); }} admin={admin} onEdit={() => setForm({ team: shownView.team })} onDelete={() => setDoomed(shownView.team)} onLead={lead} onSignedOut={onSignedOut} /></TabsContent>}
          {!error && tab === ALL && <TabsContent value={ALL}><ConversationCard views={views} onSignedOut={onSignedOut} /></TabsContent>}
        </Tabs>
      )}
      {playbooks && <PlaybooksPanel admin={admin} agents={agents} onClose={() => setPlaybooks(false)} onTeamsChanged={load} onSignedOut={onSignedOut} />}
      {admin && form && <TeamForm team={form.team} agents={agents} onClose={() => setForm(null)} onSaved={() => { setForm(null); load(); }} onSignedOut={onSignedOut} />}
      <ConfirmDialog open={!!doomed} title={`Delete team ${doomed?.name || ""}?`} action="Delete team" tone="danger" onConfirm={remove} onCancel={() => setDoomed(null)}>
        Its sessions leave the team and are told; its open tasks are dropped. The agents keep working on their own.
      </ConfirmDialog>
    </main>
  );
}
