import { describe, it, expect, beforeEach } from "vitest";
import { closeLayer, leaveTo, openLayer, replaceHash, resetHistoryForTests, trackHistory } from "@/lib/history";

// Back closes the topmost layer first (Mobile 3.3). jsdom keeps a real session
// history: back() and go() fire popstate a moment later.
const settle = () => new Promise((r) => setTimeout(r, 30));

beforeEach(async () => {
  resetHistoryForTests();
  location.hash = "#/agents";
  await settle();
  trackHistory();
});

describe("history layers", () => {
  it("Back closes the open layer and stays on the page", async () => {
    let closed = 0;
    openLayer(() => { closed++; });
    expect(location.hash).toBe("#/agents"); // a layer keeps the address
    history.back();
    await settle();
    expect(closed).toBe(1);
    expect(location.hash).toBe("#/agents");
  });

  it("Back closes stacked layers one at a time, topmost first", async () => {
    const shut = [];
    openLayer(() => shut.push("sheet"));
    openLayer(() => shut.push("dialog"));
    history.back();
    await settle();
    expect(shut).toEqual(["dialog"]);
    history.back();
    await settle();
    expect(shut).toEqual(["dialog", "sheet"]);
  });

  it("a layer closed with Escape or Close takes its entry back, so Back then leaves the page", async () => {
    location.hash = "#/inbox";
    await settle();
    let closed = 0;
    const key = openLayer(() => { closed++; });
    const length = history.length;
    closeLayer(key);
    await settle();
    expect(closed).toBe(0); // closed by its own code, not again by Back
    history.back();
    await settle();
    expect(location.hash).toBe("#/agents");
    expect(history.length).toBe(length); // the entry was gone back over, not added to
  });

  it("a page opened from a layer: Back returns to the page under it, not to the closed layer", async () => {
    const key = openLayer(() => {});
    location.hash = "#/usage"; // a link in the More sheet
    closeLayer(key); // the sheet closes as the page changes
    await settle();
    expect(location.hash).toBe("#/usage");
    history.back();
    await settle();
    expect(location.hash).toBe("#/agents");
  });

  it("leaveTo goes back to the page a panel was opened from, else replaces the panel's entry", async () => {
    location.hash = "#/inbox";
    await settle();
    location.hash = "#/inbox/r/1";
    await settle();
    leaveTo("#/inbox");
    await settle();
    expect(location.hash).toBe("#/inbox");
    history.back(); // leaves the inbox; does not open the panel again
    await settle();
    expect(location.hash).toBe("#/agents");

    location.hash = "#/inbox/r/2"; // opened straight from the Agents page
    await settle();
    leaveTo("#/inbox");
    await settle();
    expect(location.hash).toBe("#/inbox");
    history.back();
    await settle();
    expect(location.hash).toBe("#/agents");
  });

  it("replaceHash moves on in place: Back skips the request answered before", async () => {
    location.hash = "#/inbox";
    await settle();
    location.hash = "#/inbox/r/1";
    await settle();
    replaceHash("#/inbox/r/2");
    await settle();
    history.back();
    await settle();
    expect(location.hash).toBe("#/inbox");
  });
});
