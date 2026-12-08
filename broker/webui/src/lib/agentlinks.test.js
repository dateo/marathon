import { describe, it, expect } from "vitest";
import { rewriteAgentURL, findPaths, portLinkHref, viewerHref } from "./agentlinks";

const page = { protocol: "http:", hostname: "10.0.0.4" };
const ports = [{ port: 3000, host: 8800 }, { port: 3001, host: 8801 }, { port: 3004, host: 8804 }];

describe("rewriteAgentURL", () => {
  it("sends a forwarded local port to the host port on the page's host", () => {
    for (const h of ["localhost", "127.0.0.1", "0.0.0.0", "[::1]", "claude-1"]) {
      expect(rewriteAgentURL(`http://${h}:3001/a?b#c`, "claude-1", ports, page)).toEqual({ url: "http://10.0.0.4:8801/a?b#c" });
    }
  });

  it("keeps the page's scheme", () => {
    expect(rewriteAgentURL("http://localhost:3000/", "claude-1", ports, { protocol: "https:", hostname: "stack.example" }))
      .toEqual({ url: "https://stack.example:8800/" });
  });

  it("gives a notice for a local port that is not forwarded", () => {
    const r = rewriteAgentURL("http://localhost:5173/", "claude-1", ports, page);
    expect(r.notice).toContain("5173");
    expect(r.notice).toContain("3000–3004");
  });

  it("leaves other hosts, other schemes and bad input alone", () => {
    expect(rewriteAgentURL("https://example.com", "claude-1", ports, page)).toBeNull();
    expect(rewriteAgentURL("ftp://localhost:3000", "claude-1", ports, page)).toBeNull();
    expect(rewriteAgentURL("not a url", "claude-1", ports, page)).toBeNull();
  });

  it("does nothing when the agent has no ports", () => {
    expect(rewriteAgentURL("http://localhost:3001/", "claude-1", [], page)).toBeNull();
    expect(rewriteAgentURL("http://localhost:3001/", "claude-1", undefined, page)).toBeNull();
  });
});

describe("findPaths", () => {
  it("finds a path with line and column, without the trailing dot", () => {
    const line = "wrote /home/u/src/repos/app/main.go:42:7.";
    const [h] = findPaths(line);
    expect(h).toMatchObject({ path: "/home/u/src/repos/app/main.go", line: 42, col: 7 });
    expect(line.slice(h.start, h.end)).toBe("/home/u/src/repos/app/main.go:42:7");
  });

  it("finds a path with a line only", () => {
    expect(findPaths("at /a/b.js:9")[0]).toMatchObject({ path: "/a/b.js", line: 9 });
    expect(findPaths("at /a/b.js:9")[0].col).toBeUndefined();
  });

  it("excludes trailing punctuation and a colon without digits", () => {
    expect(findPaths("see /tmp/out.html)")[0].path).toBe("/tmp/out.html");
    expect(findPaths("open '/tmp/a.txt', then")[0].path).toBe("/tmp/a.txt");
    expect(findPaths("error in /tmp/a.go: bad")[0].path).toBe("/tmp/a.go");
    expect(findPaths("(/tmp/a.go)")[0].path).toBe("/tmp/a.go");
  });

  it("finds a path at the start of the line and several per line", () => {
    expect(findPaths("/etc/hosts").map((p) => p.path)).toEqual(["/etc/hosts"]);
    expect(findPaths("cp /a/x /b/y").map((p) => p.path)).toEqual(["/a/x", "/b/y"]);
  });

  it("ignores URLs, relative paths and a lone slash", () => {
    expect(findPaths("http://x/y/z")).toEqual([]);
    expect(findPaths("https://example.com/a/b.html")).toEqual([]);
    expect(findPaths("a/b")).toEqual([]);
    expect(findPaths("src/lib/x.js")).toEqual([]);
    expect(findPaths("either / or")).toEqual([]);
  });

  it("ends a path at a space", () => {
    expect(findPaths("/home/u/My Docs/a.txt")[0].path).toBe("/home/u/My");
  });
});

describe("viewerHref", () => {
  it("builds the viewer link", () => {
    expect(viewerHref("claude-1", "/tmp/a b.txt")).toBe("/view.html?agent=claude-1&path=%2Ftmp%2Fa+b.txt");
    expect(viewerHref("claude-1", "/tmp/a.txt", 12)).toBe("/view.html?agent=claude-1&path=%2Ftmp%2Fa.txt#L12");
  });
});

describe("portLinkHref", () => {
  it("sends a URL of the agent's own machine through the broker", () => {
    for (const h of ["localhost", "127.0.0.1", "127.0.1.1", "0.0.0.0", "[::1]", "claude-1"]) {
      expect(portLinkHref(`http://${h}:8080/x?y=1`, "claude-1"))
        .toBe(`/port-link?agent=claude-1&url=${encodeURIComponent(`http://${h}:8080/x?y=1`)}`);
    }
  });

  it("leaves other URLs, and text of no agent, alone", () => {
    expect(portLinkHref("https://example.org/", "claude-1")).toBe("https://example.org/");
    expect(portLinkHref("http://claude-2:8080/", "claude-1")).toBe("http://claude-2:8080/");
    expect(portLinkHref("mailto:a@example.org", "claude-1")).toBe("mailto:a@example.org");
    expect(portLinkHref("http://localhost:8080/", "")).toBe("http://localhost:8080/");
  });
});
