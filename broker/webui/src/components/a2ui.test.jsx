import { describe, it, expect, afterEach } from "vitest";
import { render, screen, fireEvent, cleanup } from "@testing-library/react";
import { Surface, FootButtons, resolve } from "@/components/a2ui";

// The renderer must show what the broker sends (A2UI v1.0, Basic Catalog
// subset) and send back exactly what the user entered.

afterEach(cleanup);

const surface = (components, dataModel = {}) => [{
  version: "1.0",
  createSurface: { surfaceId: "s1", catalogId: "https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json", components, dataModel },
}];

const btn = (id, label, name, context, variant) => [
  { id: `${id}_label`, component: "Text", text: label },
  { id, component: "Button", child: `${id}_label`, ...(variant ? { variant } : {}), action: { event: { name, context } } },
];

function renderSurface(messages) {
  let out;
  render(<Surface id="s1" messages={messages}>{(r) => { out = r; return <div>{r.body}<FootButtons buttons={r.buttons} busy={null} onAct={() => {}} /></div>; }}</Surface>);
  return () => out;
}

describe("resolve", () => {
  it("binds only {@path}", () => {
    const model = { a: { b: "x" }, list: ["p"] };
    expect(resolve({ "@path": "/a/b" }, model)).toBe("x");
    expect(resolve({ v: { "@path": "/list" }, lit: true }, model)).toEqual({ v: ["p"], lit: true });
    // "path" is not a data binding in A2UI v1.0 (only ChildList templates use it).
    expect(resolve({ path: "/a/b" }, model)).toEqual({ path: "/a/b" });
  });
});

describe("Surface", () => {
  const form = surface([
    { id: "title", component: "Text", text: "**claude-1** asks" },
    { id: "evil", component: "Text", text: "<img src=x onerror=alert(1)> stays text" },
    { id: "name", component: "TextField", label: "Version", value: { "@path": "/form/version" }, placeholder: "4.2.0" },
    { id: "n", component: "TextField", label: "Replicas", variant: "number", value: { "@path": "/form/replicas" } },
    { id: "pick", component: "ChoicePicker", label: "Channel", variant: "mutuallyExclusive", value: { "@path": "/form/channel" },
      options: [{ label: "stable", value: "stable" }, { label: "beta", value: "beta" }] },
    ...btn("later", "Later", "ask.later", {}, "borderless"),
    ...btn("send", "Send answer", "ask.answer", { value: { "@path": "/form" } }, "primary"),
    { id: "buttons", component: "Row", children: ["later", "send"] },
    { id: "content", component: "Column", children: ["title", "evil", "name", "n", "pick", "buttons"] },
    { id: "root", component: "Card", child: "content" },
  ], { form: { version: "", replicas: "", channel: [] } });

  it("renders text, fields and the footer", () => {
    renderSurface(form);
    expect(screen.getByText("claude-1").tagName).toBe("STRONG");
    expect(screen.getByText(/stays text/).textContent).toContain("<img"); // shown, never parsed as HTML
    expect(document.querySelector("img")).toBeNull();
    expect(screen.getByLabelText("Version").getAttribute("placeholder")).toBe("4.2.0");
    expect(screen.getByLabelText("Replicas").getAttribute("inputmode")).toBe("decimal");
    // A Row of only buttons becomes the footer, primary first.
    const names = screen.getAllByRole("button").map((b) => b.textContent);
    expect(names.slice(-2)).toEqual(["Send answer", "Later"]);
  });

  it("sends what was entered, with the event name and the button id", () => {
    const get = renderSurface(form);
    fireEvent.change(screen.getByLabelText("Version"), { target: { value: "4.2.1" } });
    fireEvent.change(screen.getByLabelText("Replicas"), { target: { value: "3" } });
    fireEvent.click(screen.getByRole("radio", { name: "beta" }));
    const send = get().buttons.find((b) => b.id === "send");
    expect(send.event.name).toBe("ask.answer");
    expect(send.primary).toBe(true);
    expect(send.context()).toEqual({ value: { version: "4.2.1", replicas: "3", channel: ["beta"] } });
    expect(get().buttons.find((b) => b.id === "later").borderless).toBe(true);
  });

  it("renders chips and sends the picked option", () => {
    const get = renderSurface(surface([
      { id: "pick", component: "ChoicePicker", label: "Answer to point 1", variant: "mutuallyExclusive", displayStyle: "chips",
        value: { "@path": "/choice/0" }, options: [{ label: "Yes", value: "Yes" }, { label: "No", value: "No" }] },
      ...btn("reply", "Send to Claude", "idle.reply", { choice: { "@path": "/choice" } }, "primary"),
      { id: "buttons", component: "Row", children: ["reply"] },
      { id: "col", component: "Column", children: ["pick", "buttons"] },
      { id: "root", component: "Card", child: "col" },
    ], { choice: [[]] }));
    fireEvent.click(screen.getByRole("radio", { name: "No" }));
    expect(screen.getByRole("radio", { name: "No" }).getAttribute("aria-checked")).toBe("true");
    expect(get().buttons[0].context()).toEqual({ choice: [["No"]] });
    fireEvent.click(screen.getByRole("radio", { name: "No" })); // a second tap clears it
    expect(get().buttons[0].context()).toEqual({ choice: [[]] });
  });

  it("keeps literal context values", () => {
    const get = renderSurface(surface([
      ...btn("yes", "Yes", "ask.answer", { value: true }, "primary"),
      ...btn("no", "No", "ask.answer", { value: false }),
      { id: "buttons", component: "Row", children: ["yes", "no"] },
      { id: "root", component: "Card", child: "buttons" },
    ]));
    expect(get().buttons.map((b) => [b.id, b.context()])).toEqual([["yes", { value: true }], ["no", { value: false }]]);
  });

  it("sends the comment beside a literal answer, empty when none was typed", () => {
    const get = renderSurface(surface([
      { id: "comment", component: "TextField", label: "Comment (optional)", variant: "longText", value: { "@path": "/comment" } },
      ...btn("yes", "Yes", "ask.answer", { value: true, comment: { "@path": "/comment" } }, "primary"),
      ...btn("no", "No", "ask.answer", { value: false, comment: { "@path": "/comment" } }),
      { id: "buttons", component: "Row", children: ["yes", "no"] },
      { id: "col", component: "Column", children: ["comment", "buttons"] },
      { id: "root", component: "Card", child: "col" },
    ], { comment: "" }));
    expect(get().buttons.find((b) => b.id === "yes").context()).toEqual({ value: true, comment: "" });
    fireEvent.change(screen.getByLabelText("Comment (optional)"), { target: { value: "the firewall must change too" } });
    expect(get().buttons.find((b) => b.id === "no").context()).toEqual({ value: false, comment: "the firewall must change too" });
  });
});

describe("Ctrl+Enter in a long text field", () => {
  const reply = surface([
    { id: "text", component: "TextField", label: "Reply", variant: "longText", value: { "@path": "/reply" } },
    ...btn("later", "Later", "idle.later", {}, "borderless"),
    ...btn("send", "Send", "idle.reply", { text: { "@path": "/reply" } }, "primary"),
    { id: "buttons", component: "Row", children: ["later", "send"] },
    { id: "content", component: "Column", children: ["text", "buttons"] },
    { id: "root", component: "Card", child: "content" },
  ], { reply: "" });
  const acted = [];
  const mount = () => render(<Surface id="r1" messages={reply}>{(r) => <div>{r.body}<FootButtons buttons={r.buttons} busy={null} onAct={(b) => acted.push([b.id, b.context()])} /></div>}</Surface>);

  it("presses the primary button with what was typed", () => {
    acted.length = 0;
    mount();
    const box = screen.getByLabelText("Reply");
    fireEvent.change(box, { target: { value: "go on" } });
    fireEvent.keyDown(box, { key: "Enter", ctrlKey: true });
    expect(acted).toEqual([["send", { text: "go on" }]]);
  });
  it("Cmd+Enter too; plain Enter is a new line", () => {
    acted.length = 0;
    mount();
    const box = screen.getByLabelText("Reply");
    fireEvent.keyDown(box, { key: "Enter" });
    expect(acted).toEqual([]);
    fireEvent.keyDown(box, { key: "Enter", metaKey: true });
    expect(acted.map((a) => a[0])).toEqual(["send"]);
  });
});

describe("multiple selection", () => {
  const multi = (displayStyle) => surface([
    { id: "q0", component: "ChoicePicker", label: "Which targets?", variant: "multipleSelection", value: { "@path": "/answers/0" },
      ...(displayStyle ? { displayStyle } : {}),
      options: [{ label: "Web · the UI", value: "Web" }, { label: "API", value: "API" }, { label: "CLI", value: "CLI" }] },
    ...btn("answer", "Send answer", "answer", { answers: { "@path": "/answers" } }, "primary"),
    { id: "buttons", component: "Row", children: ["answer"] },
    { id: "content", component: "Column", children: ["q0", "buttons"] },
    { id: "root", component: "Card", child: "content" },
  ], { answers: [[]] });

  for (const style of [undefined, "chips"]) {
    it(`sends every chosen option in list order (${style || "checkboxes"})`, () => {
      const out = renderSurface(multi(style));
      const box = (name) => screen.getByRole("checkbox", { name });
      fireEvent.click(box("CLI"));
      fireEvent.click(box("Web · the UI"));
      fireEvent.click(box("API"));
      fireEvent.click(box("API")); // unchecked again
      expect(out().buttons[0].context()).toEqual({ answers: [["Web", "CLI"]] });
      expect(screen.getAllByRole("checkbox").map((c) => c.getAttribute("aria-checked"))).toEqual(["true", "false", "true"]);
    });
  }
});

describe("allowCustom", () => {
  const form = surface([
    { id: "folder_pick", component: "ChoicePicker", label: "Folder", variant: "mutuallyExclusive", filterable: true,
      "@metadata": { extensions: { marathon: { allowCustom: true, placeholder: "Search, or type a path" } } }, value: { "@path": "/folderPick" },
      options: [{ label: "The agent's working folder", value: "" }, { label: "/w/shop", value: "/w/shop" }, { label: "/w/docs", value: "/w/docs" }] },
    { id: "add_dirs", component: "ChoicePicker", label: "Also give access to", variant: "multipleSelection", filterable: true,
      "@metadata": { extensions: { marathon: { allowCustom: true, placeholder: "Search, or type a path and press Enter" } } }, value: { "@path": "/addDirs" },
      options: [{ label: "/w/shop", value: "/w/shop" }] },
    ...btn("start", "Start session", "start", { folderPick: { "@path": "/folderPick" }, addDirs: { "@path": "/addDirs" } }, "primary"),
    { id: "buttons", component: "Row", children: ["start"] },
    { id: "content", component: "Column", children: ["folder_pick", "add_dirs", "buttons"] },
    { id: "root", component: "Card", child: "content" },
  ], { folderPick: [""], addDirs: [] });

  it("takes a folder that is not in the list from the search", () => {
    const out = renderSurface(form);
    const search = screen.getByPlaceholderText("Search, or type a path");
    fireEvent.change(search, { target: { value: "/w/sh" } }); // still matches /w/shop: nothing typed is taken
    expect(out().buttons[0].context().folderPick).toEqual([""]);
    fireEvent.change(search, { target: { value: "/w/new" } });
    expect(out().buttons[0].context().folderPick).toEqual(["/w/new"]);
    expect(screen.getByText(/is used/).textContent).toContain("/w/new");
    fireEvent.change(search, { target: { value: "/w/d" } }); // matches again: the typed path goes
    expect(out().buttons[0].context().folderPick).toEqual([""]);
    fireEvent.change(search, { target: { value: "/w/docs" } }); // a listed path picks it
    expect(out().buttons[0].context().folderPick).toEqual(["/w/docs"]);
  });

  it("adds typed folders to a multiple choice with Enter or the button", () => {
    const out = renderSurface(form);
    const search = screen.getByPlaceholderText("Search, or type a path and press Enter");
    fireEvent.change(search, { target: { value: "/w/extra" } });
    fireEvent.keyDown(search, { key: "Enter" });
    expect(search.value).toBe("");
    fireEvent.click(screen.getByRole("checkbox", { name: "/w/shop" }));
    fireEvent.change(search, { target: { value: "/srv/data" } });
    fireEvent.click(screen.getByRole("button", { name: "Add “/srv/data”" }));
    expect(out().buttons[0].context().addDirs).toEqual(["/w/extra", "/w/shop", "/srv/data"]);
    // A typed folder shows as an option of its own and can be unticked.
    fireEvent.click(screen.getByRole("checkbox", { name: "/w/extra" }));
    expect(out().buttons[0].context().addDirs).not.toContain("/w/extra");
  });
});
