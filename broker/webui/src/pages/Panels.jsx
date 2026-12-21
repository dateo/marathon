import { useEffect, useRef, useState } from "react";
import { CircleCheck, MessagesSquare, SquareTerminal } from "lucide-react";
import { Button } from "@/components/ui/button";
import { SidePanel, Facts } from "@/components/panel";
import { Surface, FootButtons } from "@/components/a2ui";
import { AgentChip, KindBadge, EmptyState, ErrorLine, toast } from "@/components/common";
import { api, SignedOut } from "@/lib/api";
import { absFmt, chatHash, rel, termLink, until, untilLong, shortPath } from "@/lib/format";
import { isLocalAgent } from "@/lib/agentlooks";
import { RegionState } from "@/components/ui/region-state";

export const DONE = { allow: "Allowed", allow_always: "Allowed, and the agent remembers the rule", deny: "Denied",
  answer: "Answer sent", release: "Question handed to the terminal", reply: "Reply sent", continue: "Sent: continue the task", choose: "Answered", dismiss: "Dismissed" };

// Sends a button's A2UI action for a surface (the inbox panel and the chat).
export async function sendAction(surfaceId, b) {
  return api("/api/action", { version: "1.0", action: {
    name: b.event?.name, surfaceId, sourceComponentId: b.id,
    timestamp: new Date().toISOString(), context: b.context() } });
}

// SessionLinks: the request's session as a conversation and in its terminal.
// Always in the flyout's footer; a link that cannot work (no session id yet, a
// local-model agent without a terminal) is there but off, and says why under it.
export function SessionLinks({ item }) {
  const back = `/#/inbox/r/${item.id}`;
  const noChat = item.sessionId ? "" : "The conversation opens once the session has reported its id.";
  const noTerm = isLocalAgent(item.agent) ? "A local-model agent has no terminal." : !item.pane ? "The session's terminal window is not known." : "";
  const why = `links-why-${item.id}`;
  return (
    <span className="ml-auto flex flex-col items-end gap-1">
      <span className="flex flex-wrap items-center justify-end gap-2">
        {noChat
          ? <Button disabled aria-describedby={why}><MessagesSquare />Conversation</Button>
          : <Button asChild><a href={chatHash(item.agent, item.sessionId)}><MessagesSquare />Conversation</a></Button>}
        {noTerm
          ? <Button disabled aria-describedby={why}><SquareTerminal />Terminal</Button>
          : <Button asChild><a href={termLink(item.agent, item.pane, back)}><SquareTerminal />Terminal</a></Button>}
      </span>
      {(noChat || noTerm) && <span id={why} className="text-right text-caption text-muted">{[noChat, noTerm].filter(Boolean).join(" ")}</span>}
    </span>
  );
}

// One inbox request in the inspector: facts, the request's A2UI surface, its
// buttons, and always the links to its session.
export function ItemPanel({ item, onClose, onDone, onReplied, onSignedOut }) {
  const [busy, setBusy] = useState(null);
  const [error, setError] = useState("");
  useEffect(() => {
    if (item?.status === "failed") setError(`Not sent: ${item.error}. Reply in the terminal or try again.`);
  }, [item?.status, item?.error]);

  if (!item) {
    return (
      <SidePanel title="This request is closed" onClose={onClose}>
        <EmptyState icon={CircleCheck} title="Nothing left to do here" action={<Button onClick={onClose}>Close</Button>}>
          It was answered in the terminal, or the session moved on.
        </EmptyState>
      </SidePanel>
    );
  }
  const created = new Date(item.created);
  const onAct = async (b) => {
    setBusy(b.id); setError("");
    try {
      await sendAction(item.id, b);
      const act = String(b.event?.name || "").split(".").pop(); // "idle.reply" → "reply"
      toast(`${DONE[act] || b.label}: ${item.agent}.`);
      if (act === "reply") onReplied(item.id); // waits for the agent to confirm
      else onDone(item.id);
    } catch (e) {
      if (e instanceof SignedOut) return onSignedOut();
      setError(`Could not send “${b.label}”: ${e.message}.`);
    } finally {
      setBusy(null);
    }
  };
  const panel = ({ body, buttons }) => (
    <SidePanel onClose={onClose} title={item.summary || "Request"}
      discard={{ title: "Discard your answer?", text: "It has not been sent. The request stays in the inbox." }}
      head={<><KindBadge kind={item.kind} background={item.background} open={item.openItems?.length} /><AgentChip agent={item.agent} /></>}
      foot={<>
        {buttons.length > 0 && <FootButtons buttons={buttons} busy={busy || (item.status === "sending" ? "reply" : null)} onAct={onAct} />}
        <SessionLinks item={item} />
        {error && <ErrorLine>{error}</ErrorLine>}
      </>}>
      <Facts rows={[["Session", item.sessionTitle || ""], ["Folder", shortPath(item.cwd), true],
        ["Waiting", `${rel(created)} (since ${absFmt.format(created)})`],
        item.kind === "ask"
          ? ["Open until", item.deadline ? `${absFmt.format(new Date(item.deadline))} (${untilLong(item.deadline)})` : ""]
          : item.kind === "dialog" && item.deadline ? ["Answered", `“${item.defaultChoice}” in ${until(item.deadline)} if nobody answers here`]
          : item.deadline ? ["Terminal asks", `in ${until(item.deadline)} if nobody answers here`] : ["", ""],
        item.kind === "ask" ? ["Asked through", item.source === "phei"
          ? "phei (also answerable in its channels and at the terminal)"
          : "the stack MCP server (ask_user)"] : ["", ""]]} />
      <hr className="m-0 border-0 border-t border-line" />
      {body}
    </SidePanel>
  );
  // A request without a form (an older agent image, a kind this page has no form
  // for) still shows its facts and the links to its session.
  if (!(item.a2ui || []).some((m) => m.createSurface)) {
    return panel({ buttons: [], body: (
      <RegionState status="none" size="inline" title="No form for this request here."
        text="Answer it in the conversation or the terminal (the links below)." />
    ) });
  }
  return (
    <Surface key={item.id} id={item.id} messages={item.a2ui} agent={item.agent}>
      {panel}
    </Surface>
  );
}

// carryOver puts what was typed and chosen in the previous agent's form into
// the next one's data model: text as it was, a choice where the next form
// offers the same option (the agent and the earlier session stay its own).
export function carryOver(messages, old) {
  const create = (messages || []).map((m) => m.createSurface).find(Boolean);
  if (!create || !old) return;
  const data = create.dataModel || (create.dataModel = {});
  const offered = (key) => new Set((create.components || [])
    .filter((c) => c.component === "ChoicePicker" && c.value?.["@path"] === `/${key}`)
    .flatMap((c) => (c.options || []).map((o) => o.value)));
  for (const [key, v] of Object.entries(old)) {
    if (key === "agent" || key === "resume" || !(key in data)) continue;
    if (typeof v === "string") data[key] = v;
    else if (Array.isArray(v) && v.every((x) => offered(key).has(x))) data[key] = v;
  }
}

// "New session": the broker's A2UI form for starting another Claude session on an agent.
// team: the team chosen already (from the Teams page).
export function NewSessionPanel({ agent, team, onClose, onStarted, onSignedOut }) {
  const [surface, setSurface] = useState(null);
  const [loadError, setLoadError] = useState("");
  const [busy, setBusy] = useState(null);
  const [error, setError] = useState("");
  // The form is built for one agent: only its earlier sessions can be
  // continued. Choosing another agent in the form loads that agent's form,
  // which takes over what was typed and chosen (carryOver).
  const [picked, setPicked] = useState({ agent: agent || "", team: team || "", from: "" });
  const [shownFor, setShownFor] = useState("");
  const model = useRef(null);
  const kept = useRef(null);
  useEffect(() => {
    const q = new URLSearchParams({ layout: "tabs" });
    if (picked.agent) q.set("agent", picked.agent);
    if (picked.team) q.set("team", picked.team);
    if (picked.from) q.set("teamFrom", picked.from);
    api(`/api/new-session?${q}`).then((d) => {
      const next = structuredClone(d.a2ui);
      carryOver(next, kept.current);
      kept.current = null;
      setShownFor(d.agent || picked.agent);
      setSurface(next);
    }).catch((e) => (e instanceof SignedOut ? onSignedOut() : setLoadError(e.message)));
  }, [picked, onSignedOut]);
  const onFormChange = (path, v) => {
    if (path !== "/agent" || !v?.[0] || v[0] === shownFor) return;
    kept.current = structuredClone(model.current || {});
    setPicked({ agent: v[0], team: kept.current.team?.[0] || "", from: shownFor });
  };

  const onAct = async (b) => {
    setBusy(b.id); setError("");
    try {
      const res = await sendAction("new-session", b);
      toast(res?.team ? `Started a team session on ${res?.agent || "the agent"}.` : `Started a session on ${res?.agent || "the agent"}.`);
      onStarted?.({ agent: res?.agent || "", pane: res?.pane || "", team: res?.team || "" });
      onClose();
    } catch (e) {
      if (e instanceof SignedOut) return onSignedOut();
      setError(`Could not start the session: ${e.message}.`);
    } finally {
      setBusy(null);
    }
  };
  if (!surface) {
    return (
      <SidePanel title="New session" onClose={onClose}>
        {loadError ? <ErrorLine>Could not load the form: {loadError}.</ErrorLine> : <p className="m-0 text-muted">Loading…</p>}
      </SidePanel>
    );
  }
  return (
    <Surface id={`new-${shownFor}`} messages={surface} onChange={onFormChange} modelRef={model}>
      {({ body, buttons }) => (
        <SidePanel title="New session" onClose={onClose}
          foot={buttons.length > 0 && <>
            <FootButtons buttons={buttons} busy={busy} onAct={onAct} busyLabel="Starting the session…" />
            {error && <ErrorLine>{error}</ErrorLine>}
          </>}>
          {body}
        </SidePanel>
      )}
    </Surface>
  );
}
