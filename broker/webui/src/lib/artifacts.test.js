import { describe, it, expect } from "vitest";
import { accounts, bytes, copyState, filterArtifacts } from "@/lib/artifacts";

const f = [{ path: "index.html", bytes: 10 }];

describe("copyState", () => {
  it("tells how far the copy is from claude.ai", () => {
    expect(copyState({ files: [] })).toBe("none");
    expect(copyState({ files: f, stale: true, version: "v2", contentVersion: "v1" })).toBe("stale");
    expect(copyState({ files: f, version: "v2", contentVersion: "v1" })).toBe("outdated");
    expect(copyState({ files: f, version: "v2", contentVersion: "v2" })).toBe("current");
    expect(copyState({ files: f })).toBe("current");
  });
});

describe("filterArtifacts and accounts", () => {
  const list = [
    { slug: "a1", title: "Q3 plan", account: "bob@example.org", agent: "claude-2" },
    { slug: "b2", title: "Release notes", account: "alice@example.org", agent: "claude-3" },
    { slug: "c3", title: "Q3 numbers", account: "bob@example.org", agent: "claude-2" },
  ];
  it("needs every word in title, slug, account or agent", () => {
    expect(filterArtifacts(list, "q3 BOB").map((a) => a.slug)).toEqual(["a1", "c3"]);
    expect(filterArtifacts(list, "claude-3").map((a) => a.slug)).toEqual(["b2"]);
    expect(filterArtifacts(list, "  ")).toBe(list);
  });
  it("counts the accounts, most first", () => {
    expect(accounts([...list, { slug: "d" }])).toEqual([
      { account: "bob@example.org", count: 2 }, { account: "alice@example.org", count: 1 }, { account: "unknown account", count: 1 }]);
  });
  it("writes sizes", () => {
    expect([bytes(0), bytes(900), bytes(2048), bytes(50 * 1024), bytes(3 * 1024 * 1024)]).toEqual(["0 B", "900 B", "2.0 KB", "50 KB", "3.0 MB"]);
  });
});
