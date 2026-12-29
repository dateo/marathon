import { useEffect, useState } from "react";
import { ClipboardList, CornerDownRight, LoaderCircle, Play, Send, StepForward, X } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Field, Input, Select, Textarea } from "@/components/ui/input";
import { ErrorLine, toast } from "@/components/common";
import { api, SignedOut } from "@/lib/api";
import { TaskItem } from "@/components/taskhandoff";

// A team's tasks, at the top of its board (phei lead.go): an admin gives a
// standing team a task for its leader, and starts an open task nobody took on
// an agent. The leader splits a task for it; what it hands out meanwhile
// carries the task as parent and lists under it.

const OPEN = ["open", "assigned", "approval", "spawning"];
const FINISHED = ["done", "failed", "cancelled"];

// useFolders: the folders a new session of agent could start in (empty
// until asked, or when the broker has none).
function useFolders(agent, on, onSignedOut) {
  const [folders, setFolders] = useState([]);
  useEffect(() => {
    if (!on || !agent) return undefined;
    let live = true;
    api(`/api/new-session/folders?agent=${encodeURIComponent(agent)}`)
      .then((list) => { if (live && Array.isArray(list)) setFolders(list); })
      .catch((err) => { if (err instanceof SignedOut) onSignedOut?.(); });
    return () => { live = false; };
  }, [agent, on]);
  return folders;
}

function FolderField({ id, value, onChange, folders, required, help }) {
  return (
    <Field label="Folder" help={help} htmlFor={id}>
      <Input id={id} list={`${id}-list`} value={value} onChange={(e) => onChange(e.target.value)} required={required} translate="no" />
      <datalist id={`${id}-list`}>{folders.map((f) => <option key={f.path} value={f.path} />)}</datalist>
    </Field>
  );
}

// LeadTaskForm: "New task for the team". leaderRunning: a leader session is
// connected, so no folder is needed; otherwise the leader agent's folders.
export function LeadTaskForm({ team, leaderAgent, leaderRunning, onClose, onSent, onSignedOut }) {
  const [title, setTitle] = useState("");
  const [goal, setGoal] = useState("");
  const [doneWhen, setDoneWhen] = useState("");
  const [root, setRoot] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  // phei asks for a folder when it sees no leader, even if the board did.
  const [askedFolder, setAskedFolder] = useState(false);
  const needsFolder = !leaderRunning || askedFolder;
  const folders = useFolders(leaderAgent, needsFolder, onSignedOut);
  useEffect(() => { if (!root && folders[0]) setRoot(folders[0].path); }, [folders]);

  const submit = async (e) => {
    e.preventDefault();
    setBusy(true); setError("");
    try {
      await api(`/api/phei/teams/${encodeURIComponent(team)}/tasks`,
        { title: title.trim(), spec: { goal: goal.trim(), doneWhen: doneWhen.trim() }, ...(needsFolder ? { root: root.trim() } : {}) });
      toast(needsFolder ? `Starting ${leaderAgent} to lead it.` : "The leader has the task.");
      onSent?.(); onClose?.();
    } catch (err) {
      if (err instanceof SignedOut) onSignedOut?.();
      else { setError(err.message); if (/give the folder/.test(err.message)) setAskedFolder(true); }
    } finally { setBusy(false); }
  };
  const ready = title.trim() && goal.trim() && doneWhen.trim() && (!needsFolder || root.trim().startsWith("/"));
  return (
    <form aria-label="New task for the team" onSubmit={submit} className="flex flex-col gap-3 rounded-md border border-line p-3">
      <p className="m-0 text-caption text-muted">
        {needsFolder
          ? `No leader is running: phei starts ${leaderAgent || "the leader agent"} in the folder below to lead it.`
          : "The leader gets it, splits it across the team, and reports back to you."}
      </p>
      <Field label="Title" htmlFor={`lt-title-${team}`}>
        <Input id={`lt-title-${team}`} value={title} maxLength={200} onChange={(e) => setTitle(e.target.value)} required />
      </Field>
      <Field label="What to do" htmlFor={`lt-goal-${team}`}>
        <Textarea id={`lt-goal-${team}`} rows={3} value={goal} maxLength={8000} onChange={(e) => setGoal(e.target.value)} required />
      </Field>
      <Field label="Done when" help="A check anyone can run, such as a test that passes" htmlFor={`lt-done-${team}`}>
        <Input id={`lt-done-${team}`} value={doneWhen} maxLength={500} onChange={(e) => setDoneWhen(e.target.value)} required />
      </Field>
      {needsFolder && <FolderField id={`lt-root-${team}`} value={root} onChange={setRoot} folders={folders} required
        help="A git repository; the leader works in a worktree of it" />}
      {error && <ErrorLine>{error}</ErrorLine>}
      <div className="flex flex-wrap items-center gap-2">
        <Button type="submit" variant="primary" size="sm" disabled={busy || !ready}>
          {busy ? <LoaderCircle className="animate-spin" /> : <Send />}Give the task
        </Button>
        <Button type="button" size="sm" variant="ghost" onClick={onClose}><X />Cancel</Button>
      </div>
    </form>
  );
}

// startable: an open task nobody took, which the human can start on an agent.
export const startable = (k) => k.status === "open" && !k.assignee;

// StartTask: Start on an open task nobody took; asks which agent, and
// optionally the folder (phei's default: the repository its delegator works in).
function StartTask({ k, agents, leaderAgent, onStarted, onSignedOut }) {
  const [open, setOpen] = useState(false);
  const [agent, setAgent] = useState(() => (k.lead && leaderAgent) || agents.find((a) => a !== leaderAgent) || agents[0] || "");
  const [root, setRoot] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const folders = useFolders(agent, open, onSignedOut);
  if (!open) {
    return <Button size="sm" variant="ghost" className="shrink-0" onClick={() => setOpen(true)} aria-label={`Start ${k.title}`}><Play />Start</Button>;
  }
  const start = async (e) => {
    e.preventDefault();
    setBusy(true); setError("");
    try {
      await api(`/api/phei/teams/tasks/${encodeURIComponent(k.id)}/start`, { agent, ...(root.trim() ? { root: root.trim() } : {}) });
      toast(`Starting ${agent} on it.`);
      setOpen(false); onStarted?.();
    } catch (err) {
      if (err instanceof SignedOut) onSignedOut?.(); else setError(err.message);
    } finally { setBusy(false); }
  };
  return (
    <form aria-label={`Start ${k.title}`} onSubmit={start} className="flex w-full basis-full flex-col gap-2 rounded-md border border-line p-2">
      <Field label="Agent" htmlFor={`st-agent-${k.id}`}>
        <Select id={`st-agent-${k.id}`} value={agent} onChange={(e) => setAgent(e.target.value)}>
          {agents.map((a) => <option key={a} value={a}>{a}{a === leaderAgent ? " (leader)" : ""}</option>)}
        </Select>
      </Field>
      <FolderField id={`st-root-${k.id}`} value={root} onChange={setRoot} folders={folders}
        help="Empty: the repository of whoever handed it out" />
      {error && <ErrorLine>{error}</ErrorLine>}
      <div className="flex flex-wrap items-center gap-2">
        <Button type="submit" variant="primary" size="sm" disabled={busy || !agent || (root.trim() !== "" && !root.trim().startsWith("/"))}>
          {busy ? <LoaderCircle className="animate-spin" /> : <Play />}Start session
        </Button>
        <Button type="button" size="sm" variant="ghost" onClick={() => setOpen(false)}><X />Cancel</Button>
      </div>
    </form>
  );
}

// ContinueTask: Continue on an assigned task. The broker resumes the session
// that took it (in its folder, with its team) or, while it runs, prompts it
// to go on.
function ContinueTask({ k, onDone, onSignedOut }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const go = async () => {
    setBusy(true); setError("");
    try {
      const res = await api(`/api/teams/tasks/${encodeURIComponent(k.id)}/continue`, {});
      toast(`Told ${res?.agent || "its session"} to go on with it.`);
      onDone?.();
    } catch (err) {
      if (err instanceof SignedOut) onSignedOut?.(); else setError(err.message);
    } finally { setBusy(false); }
  };
  return (
    <>
      <Button size="sm" variant="ghost" className="shrink-0" onClick={go} disabled={busy} aria-label={`Continue ${k.title}`}
        title="Resume the session that took it, or tell it to go on">
        {busy ? <LoaderCircle className="animate-spin" /> : <StepForward />}Continue
      </Button>
      {error && <div className="basis-full"><ErrorLine>{error}</ErrorLine></div>}
    </>
  );
}

// leadTree: the tasks for the leader, newest first, each with the tasks
// handed out for it; rest is every other task.
export function leadTree(tasks) {
  const all = tasks || [];
  const leads = all.filter((k) => k.lead).sort((a, b) => String(b.created || "").localeCompare(String(a.created || "")));
  const ids = new Set(leads.map((k) => k.id));
  return {
    leads: leads.map((k) => ({ k, subs: all.filter((s) => s.parent === k.id) })),
    rest: all.filter((k) => !k.lead && !ids.has(k.parent)),
  };
}

// TeamTasks: the team's tasks, first on its board. adding: the New task form
// is open (its button sits in the board's header). admin: may give and start.
export function TeamTasks({ team, tasks, names, admin, adding, onCloseAdd, leaderAgent, leaderRunning, onReload, onSignedOut }) {
  const { leads, rest } = leadTree(tasks);
  const open = rest.filter((k) => OPEN.includes(k.status));
  const finished = rest.filter((k) => FINISHED.includes(k.status))
    .sort((a, b) => String(b.updated || "").localeCompare(String(a.updated || ""))).slice(0, 8);
  const agents = (team.agents || []).filter((a) => !a.startsWith("worker:"));
  const standing = agents.length > 0;
  const action = (k) => {
    if (!admin) return null;
    if (standing && startable(k)) return <StartTask k={k} agents={agents} leaderAgent={leaderAgent} onStarted={onReload} onSignedOut={onSignedOut} />;
    if (k.status === "assigned" && k.assignee) return <ContinueTask k={k} onDone={onReload} onSignedOut={onSignedOut} />;
    return null;
  };
  const item = (k) => <TaskItem key={k.id} k={k} names={names} tasks={tasks} action={action(k)} />;
  const waiting = [...leads.map((l) => l.k), ...leads.flatMap((l) => l.subs), ...open].filter(startable).length;
  return (
    <section aria-label="Tasks" className="flex min-w-0 flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <h3 className="m-0 text-label">Tasks</h3>
        <span className="text-caption text-muted">
          {leads.filter((l) => OPEN.includes(l.k.status)).length + open.length} open · {finished.length ? `${finished.length} finished lately` : "none finished lately"}
        </span>
        {waiting > 0 && <Badge tone="warning">{waiting} nobody took</Badge>}
      </div>
      {adding && <LeadTaskForm team={team.id} leaderAgent={leaderAgent} leaderRunning={leaderRunning}
        onClose={onCloseAdd} onSent={onReload} onSignedOut={onSignedOut} />}
      {leads.length === 0 && open.length === 0 && finished.length === 0 && !adding &&
        <p className="m-0 text-table text-muted">No tasks yet.{admin && standing ? " Give the team one with New task for the team." : ""}</p>}
      {leads.length > 0 && <div className="flex flex-col gap-1.5">
        <h4 className="m-0 text-caption font-medium text-muted">For the leader</h4>
        <ul aria-label="Tasks for the leader" className="m-0 flex list-none flex-col gap-2 p-0 text-table">
          {leads.slice(0, 6).map(({ k, subs }) => (
            <li key={k.id} className="flex min-w-0 flex-col gap-1.5" data-lead={k.id}>
              <ul className="m-0 list-none p-0">{item(k)}</ul>
              <p className="m-0 pl-2 text-caption text-faint">
                {subs.length ? `${subs.length} handed out, ${subs.filter((s) => s.status === "done").length} done` : "Nothing handed out yet"}
              </p>
              {subs.length > 0 && <ul aria-label={`Handed out for ${k.title}`} className="m-0 flex list-none flex-col gap-1.5 p-0">
                {subs.map((s) => (
                  <li key={s.id} className="relative ml-5">
                    <CornerDownRight className="absolute -left-5 top-2 size-4 text-faint" aria-hidden />
                    <ul className="m-0 list-none p-0">{item(s)}</ul>
                  </li>
                ))}
              </ul>}
            </li>
          ))}
        </ul>
      </div>}
      {open.length > 0 && <div className="flex flex-col gap-1.5">
        <h4 className="m-0 text-caption font-medium text-muted">Open</h4>
        <ul aria-label="Open tasks" className="m-0 flex list-none flex-col gap-1.5 p-0 text-table">{open.map(item)}</ul>
      </div>}
      {finished.length > 0 && <details className="flex flex-col gap-1.5">
        <summary className="cursor-pointer text-caption font-medium text-muted pointer-coarse:min-h-target-touch">Finished lately ({finished.length})</summary>
        <ul aria-label="Finished tasks" className="m-0 mt-1.5 flex list-none flex-col gap-1.5 p-0 text-table">{finished.map(item)}</ul>
      </details>}
    </section>
  );
}

// NewTaskButton: the header's button that opens the New task form.
export function NewTaskButton({ onClick }) {
  return <Button size="sm" variant="primary" onClick={onClick}><ClipboardList />New task for the team</Button>;
}
