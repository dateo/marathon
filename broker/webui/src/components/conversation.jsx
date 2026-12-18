import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ArrowRight, Check, LoaderCircle, MessagesSquare, Send } from "lucide-react";
import { Markdown } from "@/components/markdown";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/input";
import { AgentChip, ErrorLine, toast, useTick } from "@/components/common";
import { api, SignedOut } from "@/lib/api";
import { absFmt, rel } from "@/lib/format";

// The agents' conversation through phei, visible: what the sessions sent each
// other (tasks, results, notes, a leader's instructions, questions handed to
// the leader) and what the user sent them, the last day of it. The user can
// write to a session too; phei hands it over with the agent's next step.

export const KIND_LABEL = {
  task: "Task", result: "Result", note: "Note", prompt: "Instruction",
  status: "Status request", stop: "Stop", question: "Question",
};
const KIND_TONE = { task: "info", result: "success", stop: "danger", question: "warning", prompt: "info" };

// teamMatch: does message m belong to team view v (by its sessions, or by the
// agents of a standing team, so messages of sessions that ended stay)?
export function teamMatch(v, m) {
  if (!v) return true;
  const sids = new Set((v.team.members || []).map((x) => x.sessionId));
  const agents = new Set(v.team.agents || []);
  return sids.has(m.fromSession) || sids.has(m.toSession) || agents.has(m.fromAgent) || agents.has(m.toAgent);
}

const short = (sid) => String(sid || "").replace(/^cc-/, "").slice(0, 8);

function Who({ agent, session, you }) {
  if (you) return <span className="font-medium">You</span>;
  return agent ? <AgentChip agent={agent} /> : <span className="font-mono text-caption text-muted" translate="no">{short(session)}</span>;
}

function Message({ m }) {
  const you = !m.fromSession;
  return (
    <li className={`flex flex-col gap-1 rounded-md border border-line p-2.5 ${you ? "bg-subtle" : ""}`} data-message={m.id}>
      <div className="flex flex-wrap items-center gap-1.5 text-caption">
        <Who agent={m.fromAgent} session={m.fromSession} you={you} />
        <ArrowRight className="size-3.5 text-faint" aria-label="to" />
        <Who agent={m.toAgent} session={m.toSession} />
        <Badge tone={KIND_TONE[m.kind] || "neutral"}>{KIND_LABEL[m.kind] || m.kind}</Badge>
        <span className="flex-1" />
        {m.delivered
          ? <span className="inline-flex items-center gap-0.5 text-faint" title={`Delivered ${absFmt.format(new Date(m.delivered))}`}><Check className="size-3.5" aria-hidden />delivered</span>
          : <span className="text-faint">waiting</span>}
        <time className="text-faint" dateTime={m.created} title={absFmt.format(new Date(m.created))}>{rel(m.created)} ago</time>
      </div>
      {m.text && <div className="text-table"><Markdown text={m.text} agent={m.fromAgent || ""} /></div>}
    </li>
  );
}

export function ConversationCard({ views, onSignedOut }) {
  const [data, setData] = useState(null);
  const [error, setError] = useState("");
  const [team, setTeam] = useState(""); // a team id, or "" for all
  const [to, setTo] = useState("");
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const list = useRef(null);
  useTick(30000);

  const load = useCallback(async () => {
    try { setData(await api("/api/phei/conversation")); setError(""); } catch (e) {
      if (e instanceof SignedOut) onSignedOut(); else setError(e.message || "no answer");
    }
  }, [onSignedOut]);
  useEffect(() => {
    load();
    const t = setInterval(load, 5000);
    return () => clearInterval(t);
  }, [load]);

  const view = (views || []).find((v) => v.team.id === team);
  const messages = useMemo(() => (data?.messages || []).filter((m) => teamMatch(view, m)), [data, view]);
  const sessions = (data?.sessions || []).filter((s) => !view || teamMatch(view, { toSession: s.id, toAgent: s.agent }));
  const last = messages.at(-1)?.id;
  useEffect(() => { // follow the newest message, like a chat
    const el = list.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [last]);
  useEffect(() => { if (to && !sessions.some((s) => s.id === to)) setTo(""); }, [to, sessions]);

  const send = async (e) => {
    e.preventDefault();
    setBusy(true); setError("");
    try {
      await api("/api/phei/conversation", { session: to, text });
      setText("");
      toast("Sent. The agent gets it with its next step.");
      await load();
    } catch (err) {
      if (err instanceof SignedOut) onSignedOut(); else setError(err.message);
    } finally { setBusy(false); }
  };

  return (
    <Card className="min-w-0">
      <CardHeader className="flex flex-wrap items-center gap-2 border-b border-line">
        <CardTitle className="m-0 flex items-center gap-2"><MessagesSquare className="size-4" aria-hidden />Conversation</CardTitle>
        <span className="text-caption text-faint">What your agents tell each other through phei, the last day.</span>
        <span className="flex-1" />
        {(views || []).length > 0 && (
          <label className="flex items-center gap-2 text-caption text-muted">Team
            <select className="h-8 rounded-md border border-line-strong bg-surface px-2 text-table text-fg pointer-coarse:min-h-target-touch"
              value={team} onChange={(e) => setTeam(e.target.value)}>
              <option value="">All</option>
              {views.map((v) => <option key={v.team.id} value={v.team.id}>{v.team.name}</option>)}
            </select>
          </label>
        )}
      </CardHeader>
      <div className="flex flex-col gap-3 p-4">
        {error && <ErrorLine>{error}</ErrorLine>}
        {!data && !error && <p className="m-0 text-table text-muted">Asking phei…</p>}
        {data && messages.length === 0 && (
          <p className="m-0 text-table text-muted">No messages{view ? ` in ${view.team.name}` : ""} yet. Agents write each other with phei's team tools (team_message, team_task) once they are in a team.</p>
        )}
        {messages.length > 0 && (
          <ol ref={list} aria-label="Messages" className="m-0 flex max-h-[60vh] list-none flex-col gap-2 overflow-y-auto p-0">
            {messages.map((m) => <Message key={m.id} m={m} />)}
          </ol>
        )}
        {data && (
          <form aria-label="Write to an agent" onSubmit={send} className="flex flex-col gap-2 border-t border-line pt-3">
            <label className="flex flex-wrap items-center gap-2 text-caption text-muted">To
              <select className="h-8 min-w-0 rounded-md border border-line-strong bg-surface px-2 text-table text-fg pointer-coarse:min-h-target-touch"
                value={to} onChange={(e) => setTo(e.target.value)} required>
                <option value="">Choose a session…</option>
                {sessions.map((s) => <option key={s.id} value={s.id}>{s.agent} · {short(s.id)}</option>)}
              </select>
            </label>
            <Textarea aria-label="Message" rows={2} value={text} maxLength={8000} onChange={(e) => setText(e.target.value)}
              placeholder="An instruction, as if you typed it to the agent" />
            <div className="flex flex-wrap items-center gap-2">
              <Button type="submit" variant="primary" size="sm" disabled={busy || !to || !text.trim()}>
                {busy ? <LoaderCircle className="animate-spin" /> : <Send />}Send
              </Button>
              {sessions.length === 0 && <span className="text-caption text-faint">No session is connected to phei{view ? ` in ${view.team.name}` : ""}.</span>}
            </div>
          </form>
        )}
      </div>
    </Card>
  );
}
