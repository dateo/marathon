import { useEffect, useState } from "react";
import { CircleCheck, MessagesSquare } from "lucide-react";
import { Button } from "@/components/ui/button";
import { SidePanel, Facts } from "@/components/panel";
import { Surface, FootButtons } from "@/components/a2ui";
import { AgentChip, KindBadge, EmptyState, ErrorLine, toast } from "@/components/common";
import { api, SignedOut } from "@/lib/api";
import { absFmt, chatHash, rel, until, untilLong, shortPath } from "@/lib/format";

export const DONE = { allow: "Allowed", allow_always: "Allowed, and Claude remembers the rule", deny: "Denied",
  answer: "Answer sent", release: "Question handed to the terminal", reply: "Reply sent", continue: "Sent: continue the task", choose: "Answered", dismiss: "Dismissed" };

// Sends a button's A2UI action for a surface (the inbox panel and the chat).
export async function sendAction(surfaceId, b) {
  return api("/api/action", { version: "1.0", action: {
    name: b.event?.name, surfaceId, sourceComponentId: b.id,
    timestamp: new Date().toISOString(), context: b.context() } });
}

// One inbox request in the inspector: facts, the request's A2UI surface, its buttons.
export function ItemPanel({ item, onClose, onDone, onReplied, onSignedOut }) {
  const [busy, setBusy] = useState(null);
  const [error, setError] = useState("");
  useEffect(() => {
    if (item?.status === "failed") setError(`Not delivered: ${item.error}. Reply in the terminal or try again.`);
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
  return (
    <Surface key={item.id} id={item.id} messages={item.a2ui}>
      {({ body, buttons }) => (
        <SidePanel onClose={onClose} title={item.summary || "Request"}
          head={<><KindBadge kind={item.kind} background={item.background} open={item.openItems?.length} /><AgentChip agent={item.agent} /></>}
          foot={buttons.length > 0 && <>
            <FootButtons buttons={buttons} busy={busy || (item.status === "sending" ? "reply" : null)} onAct={onAct} />
            {error && <ErrorLine>{error}</ErrorLine>}
          </>}>
          {item.sessionId && item.agent && (
            <Button asChild size="sm" className="self-start"><a href={chatHash(item.agent, item.sessionId)}><MessagesSquare />Open the conversation</a></Button>
          )}
          <Facts rows={[["Folder", shortPath(item.cwd), true], ["Tmux pane", item.pane, true],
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
      )}
    </Surface>
  );
}

// "New session": the broker's A2UI form for starting another Claude session on an agent.
export function NewSessionPanel({ agent, onClose, onStarted, onSignedOut }) {
  const [surface, setSurface] = useState(null);
  const [loadError, setLoadError] = useState("");
  const [busy, setBusy] = useState(null);
  const [error, setError] = useState("");
  // The form is built for one agent: only its earlier sessions can be
  // continued. Choosing another agent in the form loads that agent's form.
  const [picked, setPicked] = useState(agent || "");
  const [shownFor, setShownFor] = useState("");
  useEffect(() => {
    api(`/api/new-session${picked ? `?agent=${encodeURIComponent(picked)}` : ""}`).then((d) => {
      setShownFor(d.agent || picked);
      setSurface(structuredClone(d.a2ui));
    }).catch((e) => (e instanceof SignedOut ? onSignedOut() : setLoadError(e.message)));
  }, [picked, onSignedOut]);
  const onFormChange = (path, v) => { if (path === "/agent" && v?.[0] && v[0] !== shownFor) setPicked(v[0]); };

  const onAct = async (b) => {
    setBusy(b.id); setError("");
    try {
      const res = await sendAction("new-session", b);
      toast(`Started a session on ${res?.agent || "the agent"}.`);
      onStarted?.({ agent: res?.agent || "", pane: res?.pane || "" });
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
    <Surface id={`new-${shownFor}`} messages={surface} onChange={onFormChange}>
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
