// The issues, work items, merge requests and pull requests a session worked
// on, from its conversation's entries: links in your messages and in the
// tools' inputs (a page the browser opened, a URL fetched), the GitHub and
// GitLab MCP tools' arguments (owner, repo, pullNumber; project_id,
// merge_request_iid), and the link a created one answers with (gh pr create,
// create_pull_request). A list or search lists many; only what a session
// names or opens counts.

// GitHub, GitLab (any host, nested groups), Azure DevOps and Jira links.
const LINKS = [
  { re: /https?:\/\/(github\.com)\/([\w.-]+\/[\w.-]+)\/(pull|issues)\/(\d+)/g,
    kind: (m) => (m[3] === "pull" ? "pr" : "issue") },
  { re: /https?:\/\/([\w.-]+(?::\d+)?)\/((?:[\w.-]+\/)+?[\w.-]+)\/-\/(merge_requests|issues|work_items)\/(\d+)/g,
    kind: (m) => ({ merge_requests: "mr", issues: "issue", work_items: "work item" })[m[3]] },
  { re: /https?:\/\/(dev\.azure\.com)\/([\w.%-]+\/[\w.%-]+)\/(?:_workitems\/edit|_git\/[\w.%-]+\/(pullrequest))\/(\d+)/g,
    kind: (m) => (m[3] ? "pr" : "work item") },
  { re: /https?:\/\/([\w.-]+(?::\d+)?)\/browse\/(([A-Z][A-Z0-9_]+)-(\d+))(?![\w-])/g,
    kind: () => "issue", jira: true },
];

// MCP tools of the GitHub and GitLab servers that act on one item.
const MCP = /^mcp__(github|gitlab)[\w-]*__(.+)$/;
const MANY = /^(list|search|my)_|_list$/;

// What a tool did to the item, from its name (and an issue_write's method).
function action(tool, detail, field) {
  const t = tool.toLowerCase();
  if (/merge_(pull|merge)_request|accept_merge/.test(t)) return "merged";
  if (/^create_(pull_request|merge_request|issue)$/.test(t) || (/_write$/.test(t) && field(detail, "method") === "create")) return "created";
  if (/(^add_|^create_|^resolve_|reply|review_write)/.test(t) && /(comment|note|reply|thread|review|discussion)/.test(t)) return "commented";
  if (/(update|_write$|assign|request_copilot|^close|^reopen)/.test(t)) return "updated";
  return "viewed";
}

// refsIn: the items linked in a text.
export function refsIn(text) {
  const out = [];
  if (!text) return out;
  for (const l of LINKS) {
    for (const m of text.matchAll(l.re)) {
      if (l.jira) out.push({ at: m.index, kind: "issue", host: m[1], project: m[3], number: m[4], key: m[2], url: m[0] });
      else out.push({ at: m.index, kind: l.kind(m), host: m[1], project: decodeURIComponent(m[2]), number: m[4], url: m[0] });
    }
  }
  // In the order they appear in the text.
  return out.sort((x, y) => x.at - y.at).map(({ at, ...ref }) => ref);
}

// The item an MCP call names in its arguments.
function mcpRef(server, tool, detail, field) {
  const num = (...names) => {
    for (const n of names) {
      const v = field(detail, n) || numberField(detail, n);
      if (v) return String(v);
    }
    return "";
  };
  const t = tool.toLowerCase();
  if (server === "github") {
    const owner = field(detail, "owner"), repo = field(detail, "repo");
    if (!owner || !repo) return null;
    const pr = /pull_request/.test(t) ? num("pullNumber", "pull_number") : "";
    const issue = /issue/.test(t) ? num("issue_number", "issueNumber") : "";
    if (!pr && !issue) return null;
    return { kind: pr ? "pr" : "issue", host: "github.com", project: `${owner}/${repo}`, number: pr || issue };
  }
  const project = field(detail, "project_id") || numberField(detail, "project_id");
  if (!project) return null;
  const mr = /merge_request|^mr_/.test(t) ? num("merge_request_iid", "mr_iid") : "";
  const issue = /issue/.test(t) ? num("issue_iid") : "";
  const work = /work_item/.test(t) ? num("work_item_iid", "iid") : "";
  if (!mr && !issue && !work) return null;
  return { kind: mr ? "mr" : issue ? "issue" : "work item", host: "gitlab", project: decodeURIComponent(String(project)), number: mr || issue || work };
}

// A number field of a tool's input (pullNumber: 64), also when cut short.
function numberField(detail, name) {
  if (!detail) return "";
  try { const v = JSON.parse(detail)[name]; if (typeof v === "number") return String(v); } catch { /* cut short */ }
  const m = new RegExp(`"${name}"\\s*:\\s*(\\d+)`).exec(detail);
  return m ? m[1] : "";
}

// A Bash command that creates one and prints its link.
const CREATES = /\b(gh\s+(pr|issue)\s+create|glab\s+(mr|issue)\s+create|az\s+repos\s+pr\s+create)\b/;

// workItems: [{kind, host, project, number, key?, url?, title?, actions, by, ts}]
// in the order the session first touched them.
export function workItems(entries, field) {
  const results = new Map();
  for (const e of entries || []) if (e.kind === "result") results.set(e.tool, e);
  const items = new Map();
  const touch = (ref, act, by, ts, title) => {
    // GitLab's MCP tools name the project, not the host: match by project.
    const id = `${ref.kind}|${ref.project}|${ref.number}`.toLowerCase();
    let it = items.get(id);
    if (!it) {
      it = { kind: ref.kind, host: ref.host, project: ref.project, number: ref.number, actions: [], by: [], ts };
      if (ref.key) it.key = ref.key;
      items.set(id, it);
    }
    if (ref.url && !it.url) it.url = ref.url;
    if (ref.host !== "gitlab" && it.host === "gitlab") it.host = ref.host;
    if (title && !it.title) it.title = title;
    if (!it.actions.includes(act)) it.actions.push(act);
    if (!it.by.includes(by)) it.by.push(by);
    it.ts = ts;
  };
  for (const e of entries || []) {
    if (e.kind === "user") {
      for (const ref of refsIn(e.text)) touch(ref, "linked", "you", e.ts);
      continue;
    }
    if (e.kind !== "tool") continue;
    const r = results.get(e.id);
    if (r?.error) continue;
    const mcp = MCP.exec(e.name || "");
    if (mcp) {
      const [, server, tool] = mcp;
      if (MANY.test(tool)) continue;
      const act = action(tool, e.detail, field);
      const named = mcpRef(server, tool, e.detail, field);
      // A created one has its number only in the answer; a read one the
      // canonical link (html_url, web_url) and its title.
      const answered = refsIn(r?.text || "").find((x) => !named || (x.kind === named.kind && x.number === named.number));
      const ref = answered ? { ...named, ...answered } : named;
      if (ref) touch(ref, act, "claude", e.ts, field(r?.text || "", "title"));
      continue;
    }
    if (e.name === "Bash") {
      const cmd = field(e.detail, "command");
      for (const ref of refsIn(cmd)) touch(ref, "viewed", "claude", e.ts);
      if (CREATES.test(cmd)) {
        const made = refsIn(r?.text || "")[0];
        if (made) touch(made, "created", "claude", e.ts);
      }
      continue;
    }
    // Browser, WebFetch and other tools: the links in their input.
    for (const ref of refsIn(e.detail)) touch(ref, "viewed", "claude", e.ts);
  }
  return [...items.values()];
}
