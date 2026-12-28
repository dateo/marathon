import { Badge } from "@/components/ui/badge";
import { AgentChip } from "@/components/common";
import { BUDGET_TONE, budgetWords } from "@/lib/budget";
import { REVIEW, escalations } from "@/lib/teamroles";

// A team task's handoff on the team board (#110): what it asks for (phei's
// spec: goal, scope, constraints, done when, inputs) and what its worker
// reported (summary, where, changes, the check it ran with its output, open
// questions). Tasks from before structured handoffs show their free text.

export const TASK_BADGE = {
  open: { tone: "warning", word: "open" },
  approval: { tone: "warning", word: "needs approval" },
  spawning: { tone: "info", word: "starting" },
  assigned: { tone: "info", word: "assigned" },
  done: { tone: "success", word: "done" },
  failed: { tone: "danger", word: "failed" },
  cancelled: { tone: "neutral", word: "cancelled" },
};

function Field({ label, children }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5">
      <dt className="text-caption text-muted">{label}</dt>
      <dd className="m-0 min-w-0 break-words text-table">{children}</dd>
    </div>
  );
}

function List({ items }) {
  return <ul className="m-0 list-disc pl-5">{items.map((s, i) => <li key={i}>{s}</li>)}</ul>;
}

function Spec({ spec }) {
  return (
    <dl className="m-0 flex flex-col gap-2">
      <Field label="Goal">{spec.goal}</Field>
      {spec.scope?.length > 0 && <Field label="Scope"><List items={spec.scope} /></Field>}
      {spec.constraints?.length > 0 && <Field label="Constraints"><List items={spec.constraints} /></Field>}
      {spec.inputs?.length > 0 && <Field label="Inputs"><List items={spec.inputs} /></Field>}
      <Field label="Done when"><code translate="no">{spec.doneWhen}</code></Field>
    </dl>
  );
}

function Report({ report }) {
  const where = [report.branch, report.commit].filter(Boolean).join(" · ");
  return (
    <dl className="m-0 flex flex-col gap-2">
      <Field label="Summary">{report.summary}</Field>
      {where && <Field label="Where"><code translate="no">{where}</code></Field>}
      {report.changed?.length > 0 && <Field label="Changed"><List items={report.changed} /></Field>}
      {report.verified && <Field label="Verified with"><code translate="no">{report.verified}</code></Field>}
      {report.evidence && <Field label="Output">
        <pre className="m-0 max-h-48 overflow-auto whitespace-pre-wrap rounded-sm bg-subtle p-2 text-data" translate="no">{report.evidence}</pre>
      </Field>}
      {report.openQuestions?.length > 0 && <Field label="Open questions"><List items={report.openQuestions} /></Field>}
    </dl>
  );
}

// CHECK: a done task's done_when, run again apart from its worker (broker/checks.go).
const CHECK = {
  pass: { tone: "success", word: "check passed" },
  fail: { tone: "danger", word: "check failed" },
  error: { tone: "warning", word: "check did not run" },
  not_runnable: { tone: "neutral", word: "no command to check" },
};

function Check({ check }) {
  const c = CHECK[check.state] || { tone: "neutral", word: check.state };
  return (
    <section aria-label="The check run again" className="flex flex-col gap-1.5">
      <h4 className="m-0 text-caption font-medium text-muted">Checked again</h4>
      <p className="m-0 text-caption text-muted">
        {c.word}{check.command && <> · <code translate="no">{check.command}</code></>}
        {check.state === "fail" && <> exited {check.exit}</>}
        {check.commit && <> on <code translate="no">{check.commit.slice(0, 12)}</code></>}
      </p>
      {check.tail && <pre className="m-0 max-h-48 overflow-auto whitespace-pre-wrap break-words rounded-sm bg-sunken p-2 text-caption">{check.tail}</pre>}
    </section>
  );
}

const Text = ({ children }) => <p className="m-0 whitespace-pre-wrap break-words text-table">{children}</p>;

// Placed: how phei placed a spawned task with the team's playbook: its role,
// the rule that gave its tier, the attempts before it and its review.
function Placed({ k, tasks }) {
  const before = escalations(k, tasks);
  const review = k.review && (tasks || []).find((t) => t.id === k.review);
  const of = k.reviewOf && (tasks || []).find((t) => t.id === k.reviewOf);
  return (
    <section aria-label="How phei placed it" className="flex flex-col gap-1">
      <h4 className="m-0 text-caption font-medium text-muted">How phei placed it</h4>
      {k.role && <p className="m-0 text-caption text-muted">Role {k.role}{k.tier ? `, ${k.tier} tier` : ", default tier"}{k.rule ? ` · ${k.rule}` : ""}</p>}
      {k.escalatedFrom && <p className="m-0 text-caption text-muted">
        Attempt {before.length + 1}, after {before.length ? before.map((t) => `${t.id} (${t.tier || "default"})`).join(", ") : k.escalatedFrom} failed
      </p>}
      {k.reviewOf && <p className="m-0 text-caption text-muted">Reviews {of ? `“${of.title}”` : k.reviewOf}</p>}
      {k.reviewState && <p className="m-0 text-caption text-muted">
        {(REVIEW[k.reviewState] || { word: k.reviewState }).word}{review ? ` · ${review.spawnAgent || ""} in ${review.id}` : k.review ? ` · ${k.review}` : ""}
      </p>}
    </section>
  );
}

// action: a control beside the task (outside its summary, so it does not open it).
export function TaskItem({ k, names, tasks, action }) {
  const b = TASK_BADGE[k.status] || { tone: "neutral", word: k.status || "unknown" };
  const agent = k.assignee && names.get(k.assignee)?.agent;
  const hasAsk = k.spec || k.instructions, hasResult = k.report || k.result;
  return (
    <li className="flex min-w-0 flex-wrap items-start gap-1.5">
      <details className="group min-w-0 flex-1 rounded-md border border-line">
        <summary className="flex min-w-0 cursor-pointer list-none flex-wrap items-center gap-2 px-2 py-1.5 pointer-coarse:min-h-target-touch [&::-webkit-details-marker]:hidden">
          <Badge tone={b.tone}>{b.word}</Badge>
          <span className="min-w-0 flex-1 truncate" title={k.title}>{k.title}</span>
          {k.spec && <span className="text-caption text-faint" title="Has a structured spec">spec</span>}
          {k.report && <span className="text-caption text-faint" title="Has a structured report">report</span>}
          {k.role && <span className="text-caption text-faint" title="Playbook role">{k.role}</span>}
          {k.escalatedFrom && <span className="text-caption text-faint" title="Tried again one tier up">retry</span>}
          {REVIEW[k.reviewState] && <Badge tone={REVIEW[k.reviewState].tone}>{REVIEW[k.reviewState].word}</Badge>}
          {k.check && CHECK[k.check.state] && k.check.state !== "not_runnable" && <Badge tone={CHECK[k.check.state].tone}>{CHECK[k.check.state].word}</Badge>}
          {k.breaker && <Badge tone="danger">stopped</Badge>}
          {k.budget > 0 && (BUDGET_TONE[k.budgetState]
            ? <Badge tone={BUDGET_TONE[k.budgetState]}>{k.budgetState === "stopped" ? "over budget" : "budget 80 %"}</Badge>
            : <span className="text-caption text-faint">{budgetWords(k)}</span>)}
          {agent && <AgentChip agent={agent} />}
        </summary>
        <div className="flex flex-col gap-3 border-t border-line p-2">
          {hasAsk && <section aria-label="What the task asks for" className="flex flex-col gap-1.5">
            <h4 className="m-0 text-caption font-medium text-muted">Asks for</h4>
            {k.spec ? <Spec spec={k.spec} /> : <Text>{k.instructions}</Text>}
          </section>}
          {hasResult && <section aria-label="What the worker reported" className="flex flex-col gap-1.5">
            <h4 className="m-0 text-caption font-medium text-muted">Reported</h4>
            {k.report ? <Report report={k.report} /> : <Text>{k.result}</Text>}
          </section>}
          {(k.role || k.escalatedFrom || k.reviewOf || k.reviewState) && <Placed k={k} tasks={tasks} />}
          {k.check && <Check check={k.check} />}
          {k.budget > 0 && <p className={`m-0 text-caption ${k.budgetState ? "text-warning" : "text-muted"}`}>
            Token {budgetWords(k)}.{k.budgetState === "stopped" ? " Its session was stopped; the leader or you raise the budget to let it go on." : ""}
          </p>}
          {k.breaker && <p className="m-0 text-caption text-warning">
            Stopped: {k.breaker}. Split it into smaller tasks, cancel it, or let it go on (the leader with <code translate="no">team_task resume</code>, or you in the inbox).
          </p>}
          {!hasAsk && !hasResult && !k.check && !k.role && !k.escalatedFrom && !(k.budget > 0) && !k.breaker && <p className="m-0 text-caption text-muted">No details.</p>}
        </div>
      </details>
      {action}
    </li>
  );
}
