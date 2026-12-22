import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, fireEvent, within } from "@testing-library/react";

const calls = [];
let browserInfo = { live: false };
let dockerOff = false;
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path) => {
    calls.push(path);
    if (path.startsWith("/api/live/browser")) return browserInfo;
    if (path === "/api/live/vm/vms") return { vms: [{ name: "fw6d", running: true }, { name: "other", running: true }, { name: "old", running: false }] };
    if (path.startsWith("/api/live/vm/console")) return { text: "testudo login: " };
    if (path.startsWith("/api/live/docker/containers")) {
      if (dockerOff) throw new Error("Docker for the agents is off: set DOCKER_FOR_AGENTS=on in .env and run make up");
      return { containers: [
        { id: "a".repeat(64), name: "web", image: "nginx", state: "running", status: "Up 3 minutes", agent: "claude-1", ports: ["8080->80/tcp"] },
        { id: "b".repeat(64), name: "", image: "redis", state: "exited", status: "Exited (0) 1 hour ago", agent: "claude-1" },
      ] };
    }
    if (path.startsWith("/api/live/docker/logs")) return { text: path.includes("aaaa") ? "nginx ready\n" : "redis bye\n", running: true };
    return {};
  }),
}));
vi.mock("@novnc/novnc", () => ({ default: class extends EventTarget { focus() {} disconnect() {} } }));
// Pictures load at once (jsdom loads none), and dialogs open (jsdom has no showModal).
globalThis.Image = class { set src(v) { this._src = v; setTimeout(() => this.onload?.(), 0); } get src() { return this._src; } };
HTMLDialogElement.prototype.showModal ||= function showModal() { this.open = true; };
HTMLDialogElement.prototype.close ||= function close() { this.open = false; };
const { LivePane, livePaneTab, absPath, publicURL, wideWidth } = await import("@/components/livepane");

afterEach(() => { cleanup(); calls.length = 0; });

const entries = [
  { kind: "tool", id: "a", name: "Edit", detail: JSON.stringify({ file_path: "/w/app/src/main.go" }), ts: "2026-12-03T09:00:00Z" },
  { kind: "tool", id: "d", name: "mcp__playwright__browser_navigate", detail: JSON.stringify({ url: "https://example.org" }), ts: "2026-12-03T09:01:00Z", title: "Opened example.org" },
  { kind: "result", tool: "d", ts: "2026-12-03T09:01:02Z", page: { url: "https://example.org/", title: "Example" }, images: [{ ref: "s1" }] },
  { kind: "tool", id: "e", name: "mcp__qemu__vm_start", detail: JSON.stringify({ name: "fw6d" }), ts: "2026-12-03T09:02:00Z" },
];

describe("LivePane", () => {
  it("opens on a running VM, lists the session's VM first and shows its console", async () => {
    render(<LivePane agent="claude-1" session="s" entries={entries} live cwd="/w/app" onClose={() => {}} />);
    expect(screen.getByRole("tab", { name: /VM/ }).getAttribute("aria-selected")).toBe("true");
    const group = await screen.findByRole("group", { name: "VMs" });
    expect(within(group).getAllByRole("button").map((b) => b.textContent)).toEqual(["fw6d", "other (other session)"]);
    expect(await screen.findByText("testudo login:")).toBeTruthy();
    expect(calls).toContain("/api/live/vm/console?name=fw6d&bytes=8192");
  });

  it("shows the browser live when the broker sees one, and the screenshots taken", async () => {
    browserInfo = { live: true, backend: "playwright" };
    render(<LivePane agent="claude-1" session="s" entries={entries} live cwd="/w/app" onClose={() => {}} />);
    fireEvent.mouseDown(screen.getByRole("tab", { name: /Browser/ }));
    expect(await screen.findByText(/Playwright, live/)).toBeTruthy();
    expect(screen.getByText("1 / 1")).toBeTruthy();
    expect(screen.getByText(/Example · https:\/\/example.org\//)).toBeTruthy();
    browserInfo = { live: false };
  });

  it("lists the session's pictures, files, pages and VMs", () => {
    render(<LivePane agent="claude-1" session="s" entries={entries} live cwd="/w/app" onClose={() => {}} />);
    fireEvent.mouseDown(screen.getByRole("tab", { name: /Session/ }));
    expect(screen.getByRole("button", { name: "Show large: Opened example.org" })).toBeTruthy();
    expect(screen.getByText("src")).toBeTruthy(); // relative to the session's folder
    expect(screen.getByRole("link", { name: "Open main.go" }).getAttribute("href")).toBe("/view.html?agent=claude-1&path=%2Fw%2Fapp%2Fsrc%2Fmain.go");
    expect(screen.getByRole("link", { name: /Example · https:\/\/example.org\// }).getAttribute("href")).toBe("https://example.org/");
    expect(screen.getByText("edited")).toBeTruthy();
    expect(screen.getByText("fw6d")).toBeTruthy();
    // Empty groups are named in one line, not shown as boxes.
    expect(screen.getByText("Nothing yet: Issues and merge requests, Skills.")).toBeTruthy();
    expect(screen.queryByText("Skills")).toBeNull();
    expect(screen.getByText("playwright")).toBeTruthy(); // MCP servers with their tools
    expect(screen.getByText("browser_navigate")).toBeTruthy();
    expect(screen.getByText("vm_start")).toBeTruthy();
  });

  it("lists the skills the session used and, folded, the ones it can use", () => {
    const more = [...entries, { kind: "skills", ts: "t", names: ["deploy", "pdf"] },
      { kind: "tool", id: "k", name: "Skill", detail: JSON.stringify({ skill: "deploy" }), ts: "t" }];
    render(<LivePane agent="claude-1" session="s" entries={more} live cwd="/w/app" onClose={() => {}} />);
    fireEvent.mouseDown(screen.getByRole("tab", { name: /Session/ }));
    expect(screen.getByText("Skills")).toBeTruthy();
    expect(screen.getByText("2 available to the session")).toBeTruthy();
    const avail = screen.getByRole("list", { name: "Skills the session can use" });
    expect(within(avail).getAllByRole("listitem").map((li) => li.textContent)).toEqual(["deploy", "pdf"]);
    expect(screen.getByText("Nothing yet: Issues and merge requests.")).toBeTruthy();
  });

  it("names the Skills group even when no skill was used, if the session has some", () => {
    render(<LivePane agent="claude-1" session="s" entries={[...entries, { kind: "skills", ts: "t", names: ["pdf"] }]} live cwd="/w/app" onClose={() => {}} />);
    fireEvent.mouseDown(screen.getByRole("tab", { name: /Session/ }));
    expect(screen.getByText("None used yet.")).toBeTruthy();
  });

  it("shows a VM's live screen full screen, to zoom", async () => {
    render(<LivePane agent="claude-1" session="s" entries={entries} live cwd="/w/app" onClose={() => {}} />);
    fireEvent.click(await screen.findByRole("button", { name: /Full screen/ }));
    const dialog = screen.getByRole("dialog", { name: "Screen of the VM fw6d, live" });
    expect(within(dialog).getByRole("img").getAttribute("src")).toMatch(/^\/api\/live\/vm\/screen\?name=fw6d&t=/);
    fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));
    expect(dialog.querySelector("img")).toBeNull();
  });

  it("joins a VM's screen from full screen", async () => {
    render(<LivePane agent="claude-1" session="s" entries={entries} live cwd="/w/app" onClose={() => {}} />);
    fireEvent.click(await screen.findByRole("button", { name: /Full screen/ }));
    const viewer = screen.getByRole("dialog", { name: "Screen of the VM fw6d, live" });
    fireEvent.click(within(viewer).getByRole("button", { name: /Join/ }));
    expect(viewer.querySelector("img")).toBeNull(); // the zoom view gives way
    const joined = await screen.findByRole("dialog", { name: "Screen of the VM fw6d, live, joined" });
    expect(within(joined).getByRole("button", { name: /Leave/ })).toBeTruthy();
    expect(calls).toContain("/api/live/join/layouts");
    fireEvent.click(within(joined).getByRole("button", { name: /Leave/ }));
    expect(screen.queryByRole("button", { name: /Leave/ })).toBeNull();
  });

  it("leaves the conversation room when wide", () => {
    expect(wideWidth(1655)).toBe(1159); // 70% of a wide screen beside the navigation
    expect(wideWidth(1015)).toBe(695); // a laptop: the conversation keeps 320px
  });

  it("makes the pane wide and back", () => {
    render(<LivePane agent="claude-1" session="s" entries={entries} live cwd="/w/app" onClose={() => {}} />);
    const root = document.documentElement;
    fireEvent.click(screen.getByRole("button", { name: "Wider" }));
    expect(root.style.getPropertyValue("--live-pane-w")).toMatch(/^\d+px$/);
    fireEvent.click(screen.getByRole("button", { name: "Default width" }));
    expect(root.style.getPropertyValue("--live-pane-w")).toBe("");
    expect(localStorage.getItem("marathon.chat.pane.width")).toBeNull();
  });

  it("lists the issues and merge requests the session worked on, with their links", () => {
    const work = [
      ...entries,
      { kind: "user", ts: "2026-12-03T08:59:00Z", text: "Please look at https://jira.example.org/browse/SHOP-17" },
      { kind: "tool", id: "g", name: "mcp__github__create_pull_request", detail: JSON.stringify({ owner: "dateo", repo: "marathon", title: "fix" }), ts: "2026-12-03T09:04:00Z" },
      { kind: "result", tool: "g", ts: "2026-12-03T09:04:01Z", text: '{"html_url":"https://github.com/dateo/marathon/pull/66","title":"fix: the hook"}' },
      { kind: "tool", id: "h", name: "mcp__gitlab__get_merge_request", detail: JSON.stringify({ project_id: 42, merge_request_iid: 12 }), ts: "2026-12-03T09:05:00Z" },
    ];
    render(<LivePane agent="claude-1" session="s" entries={work} live cwd="/w/app" onClose={() => {}} />);
    fireEvent.mouseDown(screen.getByRole("tab", { name: /Session/ }));
    const pr = screen.getByRole("link", { name: /dateo\/marathon#66/ });
    expect(pr.getAttribute("href")).toBe("https://github.com/dateo/marathon/pull/66");
    expect(pr.getAttribute("target")).toBe("_blank");
    expect(pr.textContent).toContain("fix: the hook");
    expect(screen.getByText("created")).toBeTruthy();
    expect(screen.getByRole("link", { name: "SHOP-17" }).getAttribute("href")).toBe("https://jira.example.org/browse/SHOP-17");
    expect(screen.getByText("from you")).toBeTruthy();
    expect(screen.getByText("42!12")).toBeTruthy(); // a GitLab MR without its link: no link
    expect(screen.queryByRole("link", { name: "42!12" })).toBeNull();
  });

  it("picks the first tab by what the session did", () => {
    expect(livePaneTab({ vms: [], shots: [], pages: [] })).toBe("session");
    expect(livePaneTab({ vms: [{ ended: true }], shots: [{}], pages: [] })).toBe("browser");
  });

  it("shows the agent's containers and the log of the one picked", async () => {
    const withDocker = [...entries.slice(0, 3), { kind: "tool", id: "f", name: "Bash", detail: JSON.stringify({ command: "cd app && docker compose up -d" }), ts: "2026-12-03T09:03:00Z" }];
    render(<LivePane agent="claude-1" session="s" entries={withDocker} live cwd="/w/app" onClose={() => {}} />);
    expect(screen.getByRole("tab", { name: /Docker/ }).getAttribute("aria-selected")).toBe("true");
    const list = await screen.findByRole("list", { name: "Containers" });
    expect(within(list).getByText("nginx · 8080->80/tcp")).toBeTruthy();
    expect(within(list).getByText("bbbbbbbbbbbb")).toBeTruthy(); // unnamed: its short ID
    expect(await screen.findByText("nginx ready")).toBeTruthy();
    expect(calls).toContain("/api/live/docker/containers?agent=claude-1");
    fireEvent.click(within(list).getByText("bbbbbbbbbbbb"));
    expect(await screen.findByText("redis bye")).toBeTruthy();
    fireEvent.click(screen.getByLabelText("All agents' containers"));
    await vi.waitFor(() => expect(calls).toContain("/api/live/docker/containers"));
  });

  it("says when Docker for the agents is off", async () => {
    dockerOff = true;
    render(<LivePane agent="claude-1" session="s" entries={entries} live cwd="/w/app" onClose={() => {}} />);
    fireEvent.mouseDown(screen.getByRole("tab", { name: /Docker/ }));
    expect(await screen.findByText(/Docker for the agents is off/)).toBeTruthy();
    dockerOff = false;
  });

  it("opens on Docker when the session ran docker", () => {
    expect(livePaneTab({ vms: [], shots: [{}], pages: [], docker: [{ command: "docker ps" }] })).toBe("docker");
  });
});

describe("LivePane first tab", () => {
  it("follows the conversation as it loads, until a tab is picked", () => {
    const { rerender } = render(<LivePane agent="claude-1" session="s" entries={[]} live cwd="/w/app" onClose={() => {}} />);
    expect(screen.getByRole("tab", { name: /Session/ }).getAttribute("aria-selected")).toBe("true");
    rerender(<LivePane agent="claude-1" session="s" entries={entries} live cwd="/w/app" onClose={() => {}} />);
    expect(screen.getByRole("tab", { name: /VM/ }).getAttribute("aria-selected")).toBe("true");
    fireEvent.mouseDown(screen.getByRole("tab", { name: /Session/ }));
    rerender(<LivePane agent="claude-1" session="s" entries={[...entries]} live cwd="/w/app" onClose={() => {}} />);
    expect(screen.getByRole("tab", { name: /Session/ }).getAttribute("aria-selected")).toBe("true");
    cleanup();
  });
});

describe("Session tab links", () => {
  it("makes relative files absolute and links only pages the user's browser can open", () => {
    expect(absPath("/abs/a.go", "/w")).toBe("/abs/a.go");
    expect(absPath("./src/a.go", "/w/app/")).toBe("/w/app/src/a.go");
    expect(absPath("a.go", "")).toBe("a.go");
    expect(publicURL("https://example.org/x")).toBe(true);
    expect(publicURL("http://localhost:3000/")).toBe(false);
    expect(publicURL("http://127.0.0.1:8080/")).toBe(false);
    expect(publicURL("http://session-broker:8790/")).toBe(false);
    expect(publicURL("about:blank")).toBe(false);
  });
});
