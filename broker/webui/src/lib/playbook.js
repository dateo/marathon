// Playbooks (phei's team descriptions by role; docs: phei agent-teams.md,
// "Playbooks"): the editor's form state and what goes to phei.

export const KINDS = ["docs", "change", "bug", "infra", "research"];
export const RISKS = ["low", "high"];
export const TIERS = ["small", "default", "large"];
export const ROLE_TIERS = [["", "Agent's default"], ["small", "small"], ["default", "default"], ["large", "large"], ["by_rule", "By the rules"]];

// newSpec: a lead, a builder on the rules, a catch-all rule.
export function newSpec() {
  return {
    flow: {},
    roles: [{ name: "lead", agents: [] }, { name: "builder", agents: [], tier: "by_rule" }],
    rules: [{ when: { kind: "docs" }, tier: "small" }, { otherwise: true, tier: "default" }],
    escalate: { afterFailures: 2, path: ["small", "default", "large"] },
  };
}

export const cloneSpec = (s) => JSON.parse(JSON.stringify(s || newSpec()));

// cleanSpec is the spec as phei takes it: no empty fields, numbers as numbers,
// "for" from a comma list, rule conditions only where set.
export function cleanSpec(s) {
  const out = { roles: [] };
  if (s.flow?.pstack || s.flow?.goal) out.flow = { ...(s.flow.pstack && { pstack: true }), ...(s.flow.goal && { goal: true }) };
  if (s.spawn?.mode) out.spawn = { mode: s.spawn.mode, max: Number(s.spawn.max) || 3 };
  for (const r of s.roles || []) {
    const role = { name: (r.name || "").trim(), agents: r.agents || [] };
    if (r.tier) role.tier = r.tier;
    if (Number(r.seats) > 0) role.seats = Number(r.seats);
    const forList = (Array.isArray(r.for) ? r.for : String(r.for || "").split(",")).map((x) => x.trim()).filter(Boolean);
    if (forList.length) role.for = forList;
    if (r.review) role.review = true;
    out.roles.push(role);
  }
  const rules = (s.rules || []).map((r) => {
    if (r.otherwise) return { otherwise: true, tier: r.tier };
    const when = {};
    if (r.when?.kind) when.kind = r.when.kind;
    if (r.when?.risk) when.risk = r.when.risk;
    if (Number(r.when?.filesLt) > 0) when.filesLt = Number(r.when.filesLt);
    return { when, tier: r.tier };
  });
  if (rules.length) out.rules = rules;
  const n = Number(s.escalate?.afterFailures) || 0;
  if (n > 0) out.escalate = { afterFailures: n, path: TIERS.filter((t) => s.escalate.path?.includes(t)) };
  return out;
}

const list = (xs) => `[${xs.join(", ")}]`;

// toYaml shows a playbook for reading; phei keeps it as JSON.
export function toYaml(name, spec) {
  const s = cleanSpec(spec);
  const lines = [`name: ${name || "(unnamed)"}`];
  if (s.flow) lines.push(`flow: { ${Object.keys(s.flow).map((k) => `${k}: true`).join(", ")} }`);
  if (s.spawn) lines.push(`spawn: { mode: ${s.spawn.mode}, max: ${s.spawn.max} }`);
  lines.push("roles:");
  for (const r of s.roles) {
    const parts = [`agents: ${list(r.agents)}`];
    if (r.tier) parts.push(`tier: ${r.tier}`);
    if (r.seats) parts.push(`seats: ${r.seats}`);
    if (r.for) parts.push(`for: ${list(r.for)}`);
    if (r.review) parts.push("review: true");
    lines.push(`  ${r.name || "(unnamed)"}: { ${parts.join(", ")} }`);
  }
  if (s.rules) {
    lines.push("rules:  # the first match wins");
    for (const r of s.rules) {
      const when = r.otherwise ? "otherwise: true" : `when: { ${Object.entries(r.when).map(([k, v]) => `${k}: ${v}`).join(", ")} }`;
      lines.push(`  - { ${when}, tier: ${r.tier} }`);
    }
  }
  if (s.escalate) lines.push(`escalate: { afterFailures: ${s.escalate.afterFailures}, path: ${list(s.escalate.path)} }`);
  return lines.join("\n");
}

// roleLine sums a role up in the playbook list.
export function roleLine(r) {
  const tier = r.tier === "by_rule" ? "by rule" : r.tier || "default";
  return `${r.name}: ${(r.agents || []).join(", ") || "no agent"} · ${tier}${r.review ? " · reviews" : ""}`;
}
