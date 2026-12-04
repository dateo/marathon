import { describe, it, expect } from "vitest";
import { field } from "@/lib/sessionmedia";
import { refsIn, workItems } from "@/lib/workitems";

const tool = (id, name, input, ts) => ({ kind: "tool", id, name, detail: typeof input === "string" ? input : JSON.stringify(input), ts });
const result = (id, text, extra = {}) => ({ kind: "result", tool: id, text, ts: "r", ...extra });
const brief = (items) => items.map((w) => [w.kind, w.project, w.number, w.actions.join("+"), w.by.join("+")]);

describe("refsIn", () => {
  it("finds GitHub, GitLab, Azure DevOps and Jira links", () => {
    const text = [
      "https://github.com/dateo/marathon/pull/64 and https://github.com/dateo/marathon/issues/7",
      "https://gitlab.example.net/group/sub/app/-/merge_requests/12#note_1",
      "https://gitlab.example.net/group/app/-/issues/3 https://gitlab.example.net/g/app/-/work_items/9",
      "https://dev.azure.com/org/proj/_workitems/edit/123 https://dev.azure.com/org/proj/_git/repo/pullrequest/45",
      "https://jira.example.org/browse/SHOP-17.",
    ].join("\n");
    expect(refsIn(text).map((r) => [r.kind, r.host, r.project, r.number])).toEqual([
      ["pr", "github.com", "dateo/marathon", "64"],
      ["issue", "github.com", "dateo/marathon", "7"],
      ["mr", "gitlab.example.net", "group/sub/app", "12"],
      ["issue", "gitlab.example.net", "group/app", "3"],
      ["work item", "gitlab.example.net", "g/app", "9"],
      ["work item", "dev.azure.com", "org/proj", "123"],
      ["pr", "dev.azure.com", "org/proj", "45"],
      ["issue", "jira.example.org", "SHOP", "17"],
    ]);
  });
  it("skips links that are not one item", () => {
    expect(refsIn("https://github.com/o/r/pull/new/feat https://github.com/o/r/actions/runs/1?pr=65 https://gitlab.x/g/p/-/merge_requests/new")).toEqual([]);
  });
});

describe("workItems", () => {
  it("collects what the MCP tools created, read, commented on and merged", () => {
    const entries = [
      tool("a", "mcp__github__create_pull_request", { owner: "dateo", repo: "marathon", head: "x", base: "main", title: "fix" }, "t1"),
      result("a", '{"html_url":"https://github.com/dateo/marathon/pull/66","id":"1"}'),
      tool("b", "mcp__github__pull_request_read", { method: "get", owner: "dateo", repo: "marathon", pullNumber: 66 }, "t2"),
      result("b", '{"additions":1,"title":"fix(agents): the docker hook","number":66}'),
      tool("c", "mcp__github__merge_pull_request", { owner: "dateo", repo: "marathon", pullNumber: 66 }, "t3"),
      tool("d", "mcp__github__issue_write", { method: "create", owner: "dateo", repo: "marathon", title: "x" }, "t4"),
      result("d", '{"url":"https://github.com/dateo/marathon/issues/70"}'),
      tool("e", "mcp__gitlab__get_merge_request", { project_id: "group/app", merge_request_iid: "12" }, "t5"),
      result("e", '{"iid":12,"title":"Retry payments","web_url":"https://gitlab.example.net/group/app/-/merge_requests/12"}'),
      tool("f", "mcp__gitlab__create_merge_request_thread", { project_id: "group/app", merge_request_iid: 12, body: "nit" }, "t6"),
      tool("g", "mcp__gitlab__create_issue_note", { project_id: 42, issue_iid: 5, body: "done" }, "t7"),
    ];
    const items = workItems(entries, field);
    expect(brief(items)).toEqual([
      ["pr", "dateo/marathon", "66", "created+viewed+merged", "claude"],
      ["issue", "dateo/marathon", "70", "created", "claude"],
      ["mr", "group/app", "12", "viewed+commented", "claude"],
      ["issue", "42", "5", "commented", "claude"],
    ]);
    expect(items[0].url).toBe("https://github.com/dateo/marathon/pull/66");
    expect(items[0].title).toBe("fix(agents): the docker hook");
    expect(items[2]).toMatchObject({ host: "gitlab.example.net", title: "Retry payments", url: "https://gitlab.example.net/group/app/-/merge_requests/12" });
  });

  it("leaves out lists, searches and failed calls", () => {
    const entries = [
      tool("a", "mcp__github__list_pull_requests", { owner: "o", repo: "r" }, "t1"),
      result("a", "https://github.com/o/r/pull/1 https://github.com/o/r/pull/2"),
      tool("b", "mcp__gitlab__my_issues", {}, "t2"),
      result("b", "https://gitlab.x/g/p/-/issues/4"),
      tool("c", "mcp__github__pull_request_read", { owner: "o", repo: "r", pullNumber: 9 }, "t3"),
      result("c", "Not Found", { error: true }),
      tool("d", "Bash", { command: "gh pr list" }, "t4"),
      result("d", "https://github.com/o/r/pull/3"),
    ];
    expect(workItems(entries, field)).toEqual([]);
  });

  it("takes links from your messages, Bash, the browser and fetches, and what gh creates", () => {
    const entries = [
      { kind: "user", ts: "t0", text: "Please fix https://jira.example.org/browse/SHOP-17 and review https://github.com/o/r/pull/5" },
      tool("a", "Bash", { command: "gh pr view https://github.com/o/r/pull/5 --comments" }, "t1"),
      tool("b", "Bash", { command: "gh pr create --fill" }, "t2"),
      result("b", "https://github.com/o/r/pull/6\n"),
      tool("c", "mcp__playwright__browser_navigate", { url: "https://gitlab.x/g/p/-/issues/4" }, "t3"),
      tool("d", "WebFetch", { url: "https://dev.azure.com/org/proj/_workitems/edit/123", prompt: "summary" }, "t4"),
    ];
    expect(brief(workItems(entries, field))).toEqual([
      ["issue", "SHOP", "17", "linked", "you"],
      ["pr", "o/r", "5", "linked+viewed", "you+claude"],
      ["pr", "o/r", "6", "created", "claude"],
      ["issue", "g/p", "4", "viewed", "claude"],
      ["work item", "org/proj", "123", "viewed", "claude"],
    ]);
  });

  it("reads the number of a call the relay cut short", () => {
    const cut = '{"owner":"o","repo":"r","pullNumber":12,"body":"a very long rev';
    expect(brief(workItems([tool("a", "mcp__github__pull_request_review_write", cut, "t1")], field)))
      .toEqual([["pr", "o/r", "12", "commented", "claude"]]);
  });
});
