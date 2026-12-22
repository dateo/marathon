// What a session worked with, from its conversation's entries: the pictures
// (tool screenshots and pasted ones), the files it read and changed, the pages
// its browser visited, the VMs it started, its docker commands, the skills it
// used and the ones it could use (Claude Code's latest listing), the MCP servers it called, and the issues and merge requests it worked
// on (lib/workitems.js). For the session tree and the live pane beside the chat.

import { BROWSER_TOOL } from "@/components/chatmedia";
import { workItems } from "@/lib/workitems";

const QEMU_TOOL = /^mcp__qemu__/;
const DOCKER_CMD = /(^|[\s;&|(])docker(\s|$)/;
// mcp__<server>__<tool>; a server's name has no double underscore.
const MCP_TOOL = /^mcp__(.+?)__(.+)$/;
// Claude Code's own tools that read an MCP server's resources ({server}).
const MCP_RESOURCE_TOOLS = { ListMcpResourcesTool: "list resources", ReadMcpResourceTool: "read resource" };
const FILE_OPS = { Read: "read", Write: "written", Edit: "edited", MultiEdit: "edited", NotebookEdit: "edited" };

// field: a string field of a tool's input JSON, also when the relay cut the
// JSON short (it keeps 4,000 characters; the path comes first).
export function field(detail, name) {
  if (!detail) return "";
  try { const v = JSON.parse(detail)[name]; if (typeof v === "string") return v; } catch { /* cut short */ }
  const m = new RegExp(`"${name}"\\s*:\\s*"((?:[^"\\\\]|\\\\.)*)"`).exec(detail);
  if (!m) return "";
  try { return JSON.parse(`"${m[1]}"`); } catch { return m[1]; }
}

export function sessionMedia(entries) {
  const results = new Map();
  for (const e of entries || []) if (e.kind === "result") results.set(e.tool, e);
  const pictures = [], files = new Map(), pages = [], vms = new Map(), shots = [], docker = [];
  const skills = new Map(), mcps = new Map();
  let available = [];
  const useSkill = (name, by, ts) => {
    const s = skills.get(name) || { name, uses: 0, by: [], ts };
    s.uses++;
    if (!s.by.includes(by)) s.by.push(by);
    s.ts = ts;
    skills.set(name, s);
  };
  for (const e of entries || []) {
    if (e.kind === "skills") { available = e.names || []; continue; }
    // A skill you started with /name (the relay marks it: Claude Code loaded
    // the skill right after the command).
    if (e.kind === "marker" && e.skill) {
      const name = (e.text || "").replace(/^Command\s+\/?/, "").trim();
      if (name) useSkill(name, "you", e.ts);
      continue;
    }
    if (e.kind === "user" && e.images?.length) {
      for (const img of e.images) pictures.push({ ...img, ts: e.ts, caption: "Your picture", source: "you" });
      continue;
    }
    if (e.kind !== "tool") continue;
    const r = results.get(e.id);
    const browser = BROWSER_TOOL.test(e.name || ""), qemu = QEMU_TOOL.test(e.name || "");
    for (const img of r?.images || []) {
      const p = { ...img, ts: r.ts || e.ts, caption: e.title, source: browser ? "browser" : qemu ? "vm" : "tool" };
      pictures.push(p);
      if (browser) shots.push({ ...p, page: r?.page || null });
    }
    const op = FILE_OPS[e.name];
    if (op) {
      const path = field(e.detail, "file_path") || field(e.detail, "notebook_path");
      if (path) {
        const f = files.get(path) || { path, ops: [], ts: e.ts };
        if (!f.ops.includes(op)) f.ops.push(op);
        f.ts = e.ts;
        files.set(path, f);
      }
    }
    if (browser) {
      const url = r?.page?.url || (/__(browser_navigate|navigate_page|new_page)$/.test(e.name) ? field(e.detail, "url") : "");
      if (url && pages[pages.length - 1]?.url !== url) pages.push({ url, title: r?.page?.title || "", ts: r?.ts || e.ts });
    }
    if (e.name === "Skill") {
      const name = field(e.detail, "skill");
      if (name && !r?.error) useSkill(name, "claude", e.ts);
    }
    const mcp = MCP_TOOL.exec(e.name || "");
    const server = mcp ? mcp[1] : MCP_RESOURCE_TOOLS[e.name] ? field(e.detail, "server") : "";
    if (server) {
      const tool = mcp ? mcp[2] : MCP_RESOURCE_TOOLS[e.name];
      const m = mcps.get(server) || { server, calls: 0, errors: 0, tools: [], ts: e.ts };
      m.calls++;
      if (r?.error) m.errors++;
      const t = m.tools.find((x) => x.name === tool);
      if (t) t.calls++; else m.tools.push({ name: tool, calls: 1 });
      m.ts = e.ts;
      mcps.set(server, m);
    }
    if (e.name === "Bash") {
      const cmd = field(e.detail, "command");
      if (cmd && DOCKER_CMD.test(cmd)) docker.push({ command: cmd, ts: e.ts });
    }
    if (qemu) {
      const name = field(e.detail, "name");
      if (name && /__vm_start$/.test(e.name)) vms.set(name, { name, ts: e.ts, ended: false });
      else if (name && /__vm_stop$/.test(e.name) && vms.has(name)) vms.get(name).ended = true;
    }
  }
  return {
    pictures, shots, files: [...files.values()], pages, vms: [...vms.values()], docker,
    skills: [...skills.values()], available, mcps: [...mcps.values()], work: workItems(entries, field),
  };
}

// fileTree: the files as nested folders, relative to the session's folder
// when they lie in it. [{name, path, children?, file?}], folders first.
export function fileTree(files, cwd = "") {
  const base = cwd && cwd.endsWith("/") ? cwd : cwd ? `${cwd}/` : "";
  const root = { children: new Map() };
  for (const f of files) {
    const shown = base && f.path.startsWith(base) ? f.path.slice(base.length) : f.path;
    const parts = shown.split("/").filter(Boolean);
    let node = root, at = shown.startsWith("/") ? "/" : "";
    parts.forEach((p, i) => {
      at = at && !at.endsWith("/") ? `${at}/${p}` : `${at}${p}`;
      // Outside the session's folder the first folder keeps its leading slash.
      const name = i === 0 && shown.startsWith("/") ? `/${p}` : p;
      if (!node.children.has(name)) node.children.set(name, i === parts.length - 1 ? { name, path: at, file: f } : { name, path: at, children: new Map() });
      node = node.children.get(name);
    });
  }
  // A folder with a single folder inside shows as one line (src/lib/…).
  const out = (node) => [...node.children.values()].map((n) => {
    if (!n.children) return n;
    let name = n.name, cur = n;
    while (cur.children.size === 1 && [...cur.children.values()][0].children) {
      cur = [...cur.children.values()][0];
      name = `${name}/${cur.name}`;
    }
    return { name, path: cur.path, children: out(cur) };
  }).sort((a, b) => (!!b.children - !!a.children) || a.name.localeCompare(b.name));
  return out(root);
}
