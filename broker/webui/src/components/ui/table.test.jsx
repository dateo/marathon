import { describe, it, expect, afterEach, vi } from "vitest";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { render, screen, fireEvent, cleanup, within } from "@testing-library/react";
import { DataTable } from "@/components/ui/table";
import { HelpPopover } from "@/components/ui/popover";

// What users see of the DataTable (dateo DataTable): headers, sorting, the row
// and card layout of each cell, and the loading, error and empty states.
afterEach(cleanup);

const hosts = [
  { name: "web-02", state: "Running", hits: 2, note: "eu-west" },
  { name: "db-01", state: "Stopped", hits: 10, note: "eu-central" },
  { name: "web-01", state: "Running", hits: 1, note: "us-east" },
];
const columns = [
  { key: "name", header: "Name", card: "title", sort: (h) => h.name, cell: (h) => <a href={`#/hosts/${h.name}`} data-row-link>{h.name}</a> },
  { key: "state", header: "State", card: "status", cell: (h) => h.state },
  { key: "hits", header: "Hits 24 h", align: "right", sort: (h) => h.hits, help: <HelpPopover label="About hits">Packets that matched.</HelpPopover>, cell: (h) => h.hits },
  { key: "note", header: "Region", cardLabel: false, cell: (h) => h.note },
  { key: "ops", header: "Operations", card: "hide", cell: (h) => <button type="button">Restart {h.name}</button> },
  { key: "more", header: <span className="sr-only">Details</span>, label: "Details", card: "more", table: false, cell: (h) => <a href={`#/hosts/${h.name}/details`}>⋯</a> },
];
const names = () => screen.getAllByRole("row").slice(1).map((r) => within(r).getAllByRole("cell")[0].textContent);

describe("DataTable", () => {
  it("is a table with a column header per column and a row per object", () => {
    render(<DataTable columns={columns} rows={hosts} rowKey={(h) => h.name} label="Hosts" />);
    expect(screen.getByRole("table", { name: "Hosts" })).toBeTruthy();
    expect(screen.getAllByRole("columnheader").map((h) => h.textContent)).toEqual(["Name", "State", "Hits 24 h", "Region", "Operations", "Details"]);
    expect(names()).toEqual(["web-02", "db-01", "web-01"]);
    // The help in a header stays a button of its own, beside the sort button.
    expect(screen.getByRole("button", { name: "About hits" })).toBeTruthy();
  });

  it("sorts by a header: numbers start descending, a second click turns the order, aria-sort says it", () => {
    render(<DataTable columns={columns} rows={hosts} rowKey={(h) => h.name} />);
    const hits = screen.getByRole("columnheader", { name: /Hits 24 h/ });
    expect(hits.getAttribute("aria-sort")).toBe("none");
    expect(screen.getByRole("columnheader", { name: "State" }).hasAttribute("aria-sort")).toBe(false);
    fireEvent.click(within(hits).getByRole("button", { name: /Hits 24 h/ }));
    expect(names()).toEqual(["db-01", "web-02", "web-01"]);
    expect(hits.getAttribute("aria-sort")).toBe("descending");
    fireEvent.click(within(hits).getByRole("button", { name: /Hits 24 h/ }));
    expect(names()).toEqual(["web-01", "web-02", "db-01"]);
    expect(hits.getAttribute("aria-sort")).toBe("ascending");
    const name = screen.getByRole("columnheader", { name: /Name/ });
    fireEvent.click(within(name).getByRole("button"));
    expect(names()).toEqual(["db-01", "web-01", "web-02"]);
    expect(name.getAttribute("aria-sort")).toBe("ascending");
    expect(hits.getAttribute("aria-sort")).toBe("none");
  });

  it("leaves the order to the page when it holds it (the address), and shows the first rows after sorting", () => {
    const onSort = vi.fn();
    render(<DataTable columns={columns} rows={hosts} rowKey={(h) => h.name} sortBy={{ key: "hits", dir: "desc" }} onSort={onSort} />);
    expect(names()).toEqual(["web-02", "db-01", "web-01"]); // the page's order, untouched
    fireEvent.click(screen.getByRole("button", { name: /Hits 24 h/ }));
    expect(onSort).toHaveBeenCalledWith("hits", "asc");
    cleanup();
    render(<DataTable columns={columns} rows={hosts} rowKey={(h) => h.name} defaultSort={{ key: "hits", dir: "desc" }} limit={2} />);
    expect(names()).toEqual(["db-01", "web-02"]);
  });

  it("marks each cell's place in a card: title, status, labelled captions, hidden, ⋯", () => {
    render(<DataTable columns={columns} rows={hosts.slice(0, 1)} rowKey={(h) => h.name} />);
    const cells = screen.getAllByRole("cell");
    const place = Object.fromEntries(cells.filter((c) => c.dataset.card !== "break").map((c) => [c.textContent, [c.dataset.card, c.dataset.label]]));
    expect(place).toEqual({
      "web-02": ["title", undefined], Running: ["status", undefined], 2: ["meta", "Hits 24 h"],
      "eu-west": ["meta", undefined], "Restart web-02": ["hide", undefined], "⋯": ["more", undefined],
    });
    // The ⋯ column shows in cards only; its header is out of the table.
    expect(screen.getByRole("columnheader", { name: "Details" }).dataset.table).toBe("off");
  });

  it("opens a row on a click anywhere but its controls, and marks the open row", () => {
    const open = vi.fn();
    render(<DataTable columns={columns} rows={hosts} rowKey={(h) => h.name} onRowClick={open} selected={(h) => h.name === "db-01"} />);
    fireEvent.click(screen.getByText("eu-central"));
    expect(open).toHaveBeenCalledWith(hosts[1], expect.anything());
    fireEvent.click(screen.getByRole("button", { name: "Restart db-01" }));
    expect(open).toHaveBeenCalledTimes(1);
    expect(screen.getByText("eu-central").closest("tr").dataset.selected).toBe("true");
    expect(screen.getByText("us-east").closest("tr").dataset.selected).toBeUndefined();
  });

  it("shows loading, error with Retry, and empty inside its card instead of rows", () => {
    const retry = vi.fn(async () => {});
    const props = { columns, rowKey: (h) => h.name, object: "hosts" };
    const { rerender } = render(<DataTable {...props} rows={[]} status="loading" />);
    expect(screen.getByText("Loading hosts").closest("[aria-busy]")).toBeTruthy();
    expect(screen.queryByRole("table")).toBeNull();
    rerender(<DataTable {...props} rows={[]} status="error" error="timeout" onRetry={retry} />);
    expect(screen.getByRole("alert").textContent).toMatch(/The hosts could not be loaded\..*timeout/);
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(retry).toHaveBeenCalled();
    rerender(<DataTable {...props} rows={[]} empty={<p>No hosts match · Clear filters</p>} />);
    expect(screen.getByText("No hosts match · Clear filters")).toBeTruthy();
    expect(screen.queryByRole("table")).toBeNull();
  });
});

// The switch between rows and cards is CSS (a container query, Interface rules:
// layout without JavaScript measurement), which jsdom does not lay out; the
// browser walk in the PR shows it at 1440, 390 and 320px. This holds the rule
// to the DataTable card: cards below a 560px container, never by window width.
describe("DataTable card list (index.css)", () => {
  const css = readFileSync(join(process.cwd(), "src/index.css"), "utf8");
  const block = css.slice(css.indexOf("@container (width < 560px)"));
  const rule = (sel) => {
    const i = block.indexOf(`${sel} {`);
    return i < 0 ? "" : block.slice(i, block.indexOf("}", i));
  };

  it("makes .dt a size container and switches below 560px of it", () => {
    expect(css).toMatch(/\.dt \{ container-type: inline-size; \}/);
    expect(block.length).toBeGreaterThan(0);
  });

  it("below it: header for screen readers only, rows as cards, captions with their labels, hidden cells gone", () => {
    expect(rule(".dt thead")).toMatch(/clip-path: inset\(50%\)/);
    expect(rule(".dt tbody tr")).toMatch(/display: flex/);
    expect(rule('.dt td[data-card="meta"][data-label]::before')).toMatch(/content: attr\(data-label\) " · "/);
    expect(rule('.dt td[data-card="hide"]')).toMatch(/display: none/);
    expect(rule(".dt [data-row-link]::after")).toMatch(/inset: 0/);
    expect(rule('.dt td[data-card="more"]')).toMatch(/position: absolute/);
  });
});
