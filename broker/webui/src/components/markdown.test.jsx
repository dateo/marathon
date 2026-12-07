import { describe, it, expect, afterEach } from "vitest";
import { render, cleanup } from "@testing-library/react";
import { Markdown, parseBlocks, splitCells } from "@/components/markdown";

afterEach(cleanup);

const md = (text) => render(<Markdown text={text} />).container;
const blocks = (text) => parseBlocks(text.split("\n"));

describe("tables", () => {
  it("renders a GFM table after a paragraph without a blank line", () => {
    const c = md([
      "I checked all six:",
      "| Node | Item | Size | Due (UTC) |",
      "|---|---|--:|---|",
      "| a0-004 | `tls-1795714656` | 216K | 2026-11-27 17:37 |",
      "| a0-003 | `db.stale-2026` | 532M | 2026-11-27 17:40 (by file time) |",
      "",
      "**1. Pangolin:** stuck.",
    ].join("\n"));
    expect(c.querySelector("p").textContent).toBe("I checked all six:");
    const ths = [...c.querySelectorAll("th")].map((t) => t.textContent);
    expect(ths).toEqual(["Node", "Item", "Size", "Due (UTC)"]);
    const rows = c.querySelectorAll("tbody tr");
    expect(rows).toHaveLength(2);
    expect(rows[0].querySelector("code").textContent).toBe("tls-1795714656");
    expect(rows[0].children[2].className).toContain("text-right");
    expect(c.textContent).not.toContain("|");
    expect(c.querySelector("strong").textContent).toBe("1. Pangolin:");
  });

  it("keeps an empty corner cell, bold cells and pipes in code", () => {
    const b = blocks("| | `fleetd` | `admin` |\n|---|---|---|\n| `scope` | `a|b` | **`kc-admin-api`** x |\n| Admin API | **401** | **200** |");
    expect(b).toHaveLength(1);
    expect(b[0].head).toEqual(["", "`fleetd`", "`admin`"]);
    expect(b[0].rows[0]).toEqual(["`scope`", "`a|b`", "**`kc-admin-api`** x"]);
    const c = md("| | a |\n|---|---|\n| x | **401** |");
    expect(c.querySelector("td strong").textContent).toBe("401");
  });

  it("pads short rows and splits escaped pipes", () => {
    expect(splitCells("| a \\| b | c |")).toEqual(["a | b", "c"]);
    const b = blocks("| a | b | c |\n| - | - | - |\n| 1 |");
    expect(b[0].rows[0]).toEqual(["1", "", ""]);
  });

  it("does not take a rule or a lone pipe for a table", () => {
    expect(blocks("text\n---")[1].t).toBe("hr");
    expect(blocks("a | b\nnext line")[0].t).toBe("p");
  });
});

describe("lists", () => {
  it("nests indented items and keeps continuation lines", () => {
    const c = md("- **What:** one\n  - nested a\n  - nested b\n- second\n  continued");
    const top = c.querySelector("ul");
    expect(top.children).toHaveLength(2);
    expect(top.querySelectorAll(":scope ul li")).toHaveLength(2);
    expect(top.children[1].textContent).toBe("secondcontinued");
  });

  it("numbers lists that restart after a paragraph", () => {
    const c = md("1. one\n\ntext\n\n2. two");
    const ols = c.querySelectorAll("ol");
    expect(ols).toHaveLength(2);
    expect(ols[1].getAttribute("start")).toBe("2");
  });

  it("drops empty items and keeps loose lists together", () => {
    const c = md("- a\n\n- b\n-\n");
    expect(c.querySelectorAll("ul")).toHaveLength(1);
    expect(c.querySelectorAll("li")).toHaveLength(2);
  });
});

describe("inline", () => {
  it("renders italic, strike, safe links and bare URLs", () => {
    const c = md("Clients → *Client scopes* → ~~old~~ [docs](https://example.org/x) and https://example.org/y. [bad](javascript:alert(1)) snake_case_name");
    expect(c.querySelector("em").textContent).toBe("Client scopes");
    expect(c.querySelector("del").textContent).toBe("old");
    const links = [...c.querySelectorAll("a")].map((a) => a.getAttribute("href"));
    expect(links).toEqual(["https://example.org/x", "https://example.org/y"]);
    expect(c.textContent).toContain("snake_case_name");
    expect(c.textContent).toContain("[bad](javascript:alert(1))");
  });

  it("keeps code verbatim", () => {
    const c = md("run `a *b* **c**` now");
    expect(c.querySelector("code").textContent).toBe("a *b* **c**");
    expect(c.querySelector("em")).toBeNull();
  });
});

describe("blocks", () => {
  it("renders fences, quotes, headings", () => {
    const c = md("## Title\n> quoted **x**\n\n```sh\nmake | tee\n```");
    expect(c.querySelector('[role="heading"]').textContent).toBe("Title");
    expect(c.querySelector("blockquote strong").textContent).toBe("x");
    expect(c.querySelector("pre").textContent).toBe("make | tee");
  });
});

describe("links of an agent", () => {
  it("open the agent's own machine through the broker, other links as written", () => {
    const c = render(<Markdown agent="claude-1" text={"Running at http://localhost:8080 and [docs](https://example.org/d)."} />).container;
    const [local, docs] = c.querySelectorAll("a");
    expect(local.textContent).toBe("http://localhost:8080");
    expect(local.getAttribute("href")).toBe("/port-link?agent=claude-1&url=http%3A%2F%2Flocalhost%3A8080");
    expect(docs.getAttribute("href")).toBe("https://example.org/d");
    expect(md("http://localhost:8080").querySelector("a").getAttribute("href")).toBe("http://localhost:8080");
  });
});
