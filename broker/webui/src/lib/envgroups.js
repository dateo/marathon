// The .env keys in groups, so the Settings page shows a few headings instead
// of one long list. A key matches the first group whose test it passes; what
// none matches lands in "Other".
export const ENV_GROUPS = [
  { id: "agents", title: "Agents", hint: "How the agents show up, their Claude Code version, skills",
    test: (k) => /^AGENT_/.test(k) || k === "CLAUDE_CODE_VERSION" || k === "SHARED_SKILLS_DIR" },
  { id: "local", title: "Local models", hint: "Your own model server for the local agents",
    test: (k) => /^(VLLM_|LLM_|LOCAL_)/.test(k) },
  { id: "access", title: "Web UI and access", hint: "Address, port, who may connect, the inbox token",
    test: (k) => /^BROKER_(TOKEN|BIND|PORT|ALLOW|QUESTION_WAIT)$/.test(k) },
  { id: "signin", title: "Sign-in (SSO)", hint: "OIDC provider, who may sign in, admins",
    test: (k) => /^BROKER_OIDC_/.test(k) },
  { id: "push", title: "Push notifications", hint: "APNs key for the iOS app, Web Push key for browsers",
    test: (k) => /^BROKER_(APNS|WEBPUSH)_/.test(k) },
  { id: "phei", title: "phei", hint: "Reaching you on your phone and in other channels",
    test: (k) => /^PHEI_/.test(k) },
  { id: "mcp", title: "MCP servers", hint: "GitLab, GitHub, Sentry, SonarQube, MegaLinter, browsers, VMs",
    test: (k) => /^(GITLAB_|GITHUB_|SENTRY_|SONARQUBE_|MEGALINTER_|MCP_|QEMU_|BROWSER_)/.test(k) },
  { id: "host", title: "Host and folders", hint: "Your user, repositories, Go, SSH, kube, certificates",
    test: (k) => /^(HOST_|SHARED_REPOS_DIR|REPOS_TARGET|NODE_EXTRA_CA_CERTS|DOCKER_REGISTRY)/.test(k) },
  { id: "speech", title: "Speech to text", hint: "Dictation in the web UI (whisper on the stack) and in the iPhone app",
    test: (k) => /^(SPEECH_TO_TEXT|WHISPER_)/.test(k) },
  { id: "ios", title: "iPhone for agents", hint: "Build and run xtool iOS apps on the iPhone attached to this machine",
    test: (k) => k === "IOS_DEVICE" },
  { id: "docker", title: "Docker for agents", hint: "Containers the agents start, each one confirmed by you",
    test: (k) => /^(DOCKER_FOR_AGENTS|DOCKER_GATE_)/.test(k) },
  { id: "other", title: "Other", hint: "", test: () => true },
];

// Keys other places set: the agent counts (Containers › Agents), the local
// agents' gateway tokens and the compose settings (scripts/agents-config.py
// writes them). Shown only on request, or when the value is wrong.
export function managedElsewhere(key, rows) {
  if (key === "AGENT_COUNT" || key === "LOCAL_AGENT_COUNT") return "Set with + and − on Containers › Agents";
  if (/^LLM_TOKEN_LOCAL_\d+$/.test(key) || key === "COMPOSE_FILE" || key === "COMPOSE_PROFILES" || key === "BROKER_WEBPUSH_PRIVATE_KEY") return "Written by the stack itself";
  const m = /^AGENT_(\d+)_LABEL$/.exec(key);
  if (m) {
    const count = Number(rows.find((r) => r.key === "AGENT_COUNT")?.value || 0);
    if (count && Number(m[1]) > count) return `For claude-${m[1]}, which this stack does not run`;
  }
  return "";
}

// groupRows: [{...group, rows, problems}] for the groups that have rows;
// problems counts the rows with a wrong value (a missing key has a default).
export function groupRows(rows) {
  const out = ENV_GROUPS.map((g) => ({ ...g, rows: [], problems: 0 }));
  for (const r of rows) {
    const g = out.find((x) => x.test(r.key));
    g.rows.push(r);
    if (r.problem) g.problems++;
  }
  return out.filter((g) => g.rows.length);
}
