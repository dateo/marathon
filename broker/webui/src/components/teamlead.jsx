import { useEffect, useState } from "react";
import { ClipboardList, CornerDownRight, LoaderCircle, Send, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Field, Input, Textarea } from "@/components/ui/input";
import { ErrorLine, toast } from "@/components/common";
import { api, SignedOut } from "@/lib/api";
import { TaskItem } from "@/components/taskhandoff";

// Tasks for the leader (phei lead.go): an admin gives a standing team a task
// with a done condition; its leader splits it, and what it hands out meanwhile
// carries the task as parent. With no leader running, phei starts the leader
// agent in the folder chosen here.

// LeadTaskForm: "New task for the team". leaderRunning: a leader session is
// connected, so no folder is needed; otherwise the leader agent's folders.
export function LeadTaskForm({ team, leaderAgent, leaderRunning, onSent, onSignedOut }) {
  const [open, setOpen] = useState(false);
  const [title, setTitle] = useState("");
  const [goal, setGoal] = useState("");
  const [doneWhen, setDoneWhen] = useState("");
  const [root, setRoot] = useState("");
  const [folders, setFolders] = useState([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  // phei asks for a folder when it sees no leader, even if the board did.
  const [askedFolder, setAskedFolder] = useState(false);
  const needsFolder = !leaderRunning || askedFolder;
  useEffect(() => {
    if (!open || !needsFolder || !leaderAgent) return undefined;
    let live = true;
    api(`/api/new-session/folders?agent=${encodeURIComponent(leaderAgent)}`)
      .then((list) => {
        if (!live || !Array.isArray(list)) return;
        setFolders(list); setRoot((r) => r || list[0]?.path || "");
      })
      .catch((err) => { if (err instanceof SignedOut) onSignedOut?.(); });
    return () => { live = false; };
  }, [open, needsFolder, leaderAgent]);

  if (!open) {
    return <Button size="sm" onClick={() => setOpen(true)} className="self-start"><ClipboardList />New task for the team</Button>;
  }
  const submit = async (e) => {
    e.preventDefault();
    setBusy(true); setError("");
    try {
      await api(`/api/phei/teams/${encodeURIComponent(team)}/tasks`,
        { title: title.trim(), spec: { goal: goal.trim(), doneWhen: doneWhen.trim() }, ...(needsFolder ? { root: root.trim() } : {}) });
      toast(needsFolder ? `Starting ${leaderAgent} to lead it.` : "The leader has the task.");
      setTitle(""); setGoal(""); setDoneWhen(""); setOpen(false);
      onSent?.();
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
      {needsFolder && <Field label="Folder" help="A git repository; the leader works in a worktree of it" htmlFor={`lt-root-${team}`}>
        <Input id={`lt-root-${team}`} list={`lt-roots-${team}`} value={root} onChange={(e) => setRoot(e.target.value)} required translate="no" />
        <datalist id={`lt-roots-${team}`}>{folders.map((f) => <option key={f.path} value={f.path} />)}</datalist>
      </Field>}
      {error && <ErrorLine>{error}</ErrorLine>}
      <div className="flex flex-wrap items-center gap-2">
        <Button type="submit" variant="primary" size="sm" disabled={busy || !ready}>
          {busy ? <LoaderCircle className="animate-spin" /> : <Send />}Give the task
        </Button>
        <Button type="button" size="sm" variant="ghost" onClick={() => setOpen(false)}><X />Cancel</Button>
      </div>
    </form>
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

// LeadTasks lists the tasks for the leader with their sub-tasks under them.
export function LeadTasks({ leads, names, tasks }) {
  if (!leads.length) return null;
  return (
    <>
      <h3 className="m-0 mt-1 text-label">Tasks for the leader</h3>
      <ul aria-label="Tasks for the leader" className="m-0 flex list-none flex-col gap-2 p-0 text-table">
        {leads.slice(0, 6).map(({ k, subs }) => {
          const done = subs.filter((s) => s.status === "done").length;
          return (
            <li key={k.id} className="flex min-w-0 flex-col gap-1.5" data-lead={k.id}>
              <ul className="m-0 list-none p-0"><TaskItem k={k} names={names} tasks={tasks} /></ul>
              <p className="m-0 pl-2 text-caption text-faint">
                {subs.length ? `${subs.length} handed out, ${done} done` : "Nothing handed out yet"}
              </p>
              {subs.length > 0 && <ul aria-label={`Handed out for ${k.title}`} className="m-0 flex list-none flex-col gap-1.5 p-0">
                {subs.map((s) => (
                  <li key={s.id} className="relative ml-5">
                    <CornerDownRight className="absolute -left-5 top-2 size-4 text-faint" aria-hidden />
                    <ul className="m-0 list-none p-0"><TaskItem k={s} names={names} tasks={tasks} /></ul>
                  </li>
                ))}
              </ul>}
            </li>
          );
        })}
      </ul>
    </>
  );
}
