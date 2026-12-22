import { describe, it, expect } from "vitest";
import { field, fileTree, sessionMedia } from "@/lib/sessionmedia";

const entries = [
  { kind: "user", ts: "t0", text: "look", images: [{ ref: "u1" }] },
  { kind: "tool", id: "a", name: "Read", detail: JSON.stringify({ file_path: "/w/app/src/main.go" }), ts: "t1", title: "Read main.go" },
  { kind: "tool", id: "b", name: "Edit", detail: '{"file_path":"/w/app/src/main.go","old_string":"x","new_str', ts: "t2" }, // cut short
  { kind: "tool", id: "c", name: "Write", detail: JSON.stringify({ file_path: "/w/app/docs/a b.md", content: "…" }), ts: "t3" },
  { kind: "tool", id: "d", name: "mcp__playwright__browser_navigate", detail: JSON.stringify({ url: "https://example.org" }), ts: "t4", title: "Opened example.org" },
  { kind: "result", tool: "d", ts: "t5", page: { url: "https://example.org/", title: "Example" }, images: [{ ref: "s1" }] },
  { kind: "tool", id: "e", name: "mcp__qemu__vm_start", detail: JSON.stringify({ name: "fw6d", drives: [] }), ts: "t6" },
  { kind: "tool", id: "f", name: "mcp__qemu__vm_screenshot", detail: JSON.stringify({ name: "fw6d" }), ts: "t7", title: "Took a screenshot of the VM" },
  { kind: "result", tool: "f", ts: "t8", images: [{ ref: "v1" }] },
  { kind: "tool", id: "g", name: "mcp__qemu__vm_stop", detail: JSON.stringify({ name: "fw6d" }), ts: "t9" },
];

describe("sessionMedia", () => {
  it("collects pictures, files, pages and VMs", () => {
    const m = sessionMedia(entries);
    expect(m.pictures.map((p) => [p.ref, p.source])).toEqual([["u1", "you"], ["s1", "browser"], ["v1", "vm"]]);
    expect(m.shots.map((s) => s.ref)).toEqual(["s1"]);
    expect(m.files).toEqual([
      { path: "/w/app/src/main.go", ops: ["read", "edited"], ts: "t2" },
      { path: "/w/app/docs/a b.md", ops: ["written"], ts: "t3" },
    ]);
    expect(m.pages).toEqual([{ url: "https://example.org/", title: "Example", ts: "t5" }]);
    expect(m.vms).toEqual([{ name: "fw6d", ts: "t6", ended: true }]);
  });
  it("reads a field from JSON the relay cut short", () => {
    expect(field('{"file_path":"/a/\\"q\\".go","content":"abc', "file_path")).toBe('/a/"q".go');
    expect(field("", "file_path")).toBe("");
  });
});

describe("fileTree", () => {
  it("nests the files under the session's folder, folders first, single folders joined", () => {
    const files = [{ path: "/w/app/src/lib/a.js", ops: ["read"] }, { path: "/w/app/README.md", ops: ["edited"] }, { path: "/etc/hosts", ops: ["read"] }];
    const t = fileTree(files, "/w/app");
    expect(t.map((n) => n.name)).toEqual(["/etc", "src/lib", "README.md"]);
    expect(t.find((n) => n.name === "src/lib").children.map((n) => n.name)).toEqual(["a.js"]);
    expect(t.find((n) => n.name === "/etc").children.map((n) => [n.name, n.path])).toEqual([["hosts", "/etc/hosts"]]);
  });
});

describe("sessionMedia skills and MCP servers", () => {
  it("lists the skills used, by Claude and by you, and the MCP servers with their tools", () => {
    const m = sessionMedia([
      { kind: "marker", ts: "t0", text: "Command /deploy", skill: true },
      { kind: "marker", ts: "t1", text: "Command /clear" }, // a built-in command, not a skill
      { kind: "tool", id: "a", name: "Skill", detail: JSON.stringify({ skill: "pdf", args: "x" }), ts: "t2" },
      { kind: "tool", id: "b", name: "Skill", detail: JSON.stringify({ skill: "deploy" }), ts: "t3" },
      { kind: "tool", id: "c", name: "Skill", detail: JSON.stringify({ skill: "nope" }), ts: "t4" },
      { kind: "result", tool: "c", ts: "t4", error: true },
      { kind: "tool", id: "d", name: "mcp__playwright__browser_navigate", detail: "{}", ts: "t5" },
      { kind: "tool", id: "e", name: "mcp__playwright__browser_click", detail: "{}", ts: "t6" },
      { kind: "tool", id: "f", name: "mcp__playwright__browser_click", detail: "{}", ts: "t7" },
      { kind: "result", tool: "f", ts: "t7", error: true },
      { kind: "tool", id: "g", name: "mcp__claude_ai_Claude_Docs__batch", detail: "{}", ts: "t8" },
      { kind: "tool", id: "h", name: "ReadMcpResourceTool", detail: JSON.stringify({ server: "sentry", uri: "x" }), ts: "t9" },
    ]);
    expect(m.skills).toEqual([
      { name: "deploy", uses: 2, by: ["you", "claude"], ts: "t3" },
      { name: "pdf", uses: 1, by: ["claude"], ts: "t2" },
    ]);
    expect(m.mcps).toEqual([
      { server: "playwright", calls: 3, errors: 1, ts: "t7", tools: [{ name: "browser_navigate", calls: 1 }, { name: "browser_click", calls: 2 }] },
      { server: "claude_ai_Claude_Docs", calls: 1, errors: 0, ts: "t8", tools: [{ name: "batch", calls: 1 }] },
      { server: "sentry", calls: 1, errors: 0, ts: "t9", tools: [{ name: "read resource", calls: 1 }] },
    ]);
  });

  it("knows the skills the session can use from the latest listing", () => {
    expect(sessionMedia([]).available).toEqual([]);
    const m = sessionMedia([
      { kind: "skills", ts: "t0", names: ["deploy", "pdf"] },
      { kind: "user", ts: "t1", text: "hi" },
      { kind: "skills", ts: "t2", names: ["deploy", "tdd"] },
    ]);
    expect(m.available).toEqual(["deploy", "tdd"]);
  });
});

describe("sessionMedia docker", () => {
  it("keeps the session's docker commands and nothing that only mentions docker", () => {
    const m = sessionMedia([
      { kind: "tool", id: "1", name: "Bash", detail: JSON.stringify({ command: "docker run --rm hello-world" }) },
      { kind: "tool", id: "2", name: "Bash", detail: JSON.stringify({ command: "cd x && docker compose up -d" }) },
      { kind: "tool", id: "3", name: "Bash", detail: JSON.stringify({ command: "cat docker-gate/main.go" }) },
      { kind: "tool", id: "4", name: "Read", detail: JSON.stringify({ file_path: "/w/docker" }) },
    ]);
    expect(m.docker.map((d) => d.command)).toEqual(["docker run --rm hello-world", "cd x && docker compose up -d"]);
  });
});
