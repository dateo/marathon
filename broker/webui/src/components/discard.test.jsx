import { describe, it, expect, afterEach, beforeEach } from "vitest";
import { useEffect, useState } from "react";
import { render, screen, fireEvent, cleanup, act } from "@testing-library/react";
import { SidePanel } from "@/components/panel";
import { Composer } from "@/pages/Chat";
import { leaveTo, resetHistoryForTests, trackHistory } from "@/lib/history";

// Back (or Close) with a typed, unsent answer asks "Discard your answer?":
// Keep editing (focused) keeps the panel and its history entry, Discard goes
// on where Back was going; without text, Back closes as before.
HTMLDialogElement.prototype.showModal ||= function showModal() { this.open = true; };
HTMLDialogElement.prototype.close ||= function close() { this.open = false; };
const settle = () => act(() => new Promise((r) => setTimeout(r, 30)));
const back = async () => { history.back(); await settle(); };
const DISCARD = { title: "Discard your answer?", text: "It has not been sent. The request stays in the inbox." };

// A page with its request panel in the address, as the app routes them.
function Inbox() {
  const [hash, setHash] = useState(location.hash);
  useEffect(() => {
    const on = () => setHash(location.hash);
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, []);
  return (
    <>
      <p>Inbox list</p>
      {hash.startsWith("#/inbox/r/") && (
        <SidePanel title="Which version?" titleKey={hash} onClose={() => leaveTo("#/inbox")} discard={DISCARD}
          foot={<button type="button">Send answer</button>}>
          <label htmlFor="answer">Answer</label><textarea id="answer" />
        </SidePanel>
      )}
    </>
  );
}
const type = (text) => {
  const box = screen.getByLabelText("Answer");
  fireEvent.focus(box);
  fireEvent.input(box, { target: { value: text } });
};
const panel = () => screen.queryByRole("heading", { name: "Which version?" });
const asking = () => screen.queryByRole("alertdialog", { name: "Discard your answer?" });

beforeEach(async () => {
  resetHistoryForTests();
  location.hash = "#/agents";
  await settle();
  trackHistory();
  location.hash = "#/inbox";
  await settle();
  location.hash = "#/inbox/r/1";
  await settle();
});
afterEach(async () => { cleanup(); await settle(); });

describe("Back with a typed answer", () => {
  it("asks first; the panel and its address stay", async () => {
    render(<Inbox />);
    type("4.2.0");
    await back();
    expect(asking()).toBeTruthy();
    expect(location.hash).toBe("#/inbox/r/1");
    expect(panel()).toBeTruthy();
    expect(screen.getByLabelText("Answer").value).toBe("4.2.0");
    // The safe choice is first and focused.
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Keep editing" }));
  });

  it("Keep editing: the panel stays with the text, and its history entry is back (Back asks again)", async () => {
    render(<Inbox />);
    type("4.2.0");
    await back();
    fireEvent.click(screen.getByRole("button", { name: "Keep editing" }));
    await settle();
    expect(asking()).toBeNull();
    expect(panel()).toBeTruthy();
    expect(location.hash).toBe("#/inbox/r/1");
    expect(screen.getByLabelText("Answer").value).toBe("4.2.0");
    await back();
    expect(asking()).toBeTruthy(); // not gone to the inbox: the entry was restored
    expect(location.hash).toBe("#/inbox/r/1");
  });

  it("Back while asking keeps editing too", async () => {
    render(<Inbox />);
    type("4.2.0");
    await back();
    await back();
    expect(asking()).toBeNull();
    expect(panel()).toBeTruthy();
    expect(location.hash).toBe("#/inbox/r/1");
  });

  it("Discard closes the panel and goes where Back was going", async () => {
    render(<Inbox />);
    type("4.2.0");
    await back();
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    await settle();
    expect(location.hash).toBe("#/inbox");
    expect(panel()).toBeNull();
    expect(asking()).toBeNull();
    await back(); // and Back then leaves the inbox, it does not open the panel again
    expect(location.hash).toBe("#/agents");
  });

  it("without text Back closes the panel without asking", async () => {
    render(<Inbox />);
    fireEvent.focus(screen.getByLabelText("Answer"));
    await back();
    expect(asking()).toBeNull();
    expect(location.hash).toBe("#/inbox");
    expect(panel()).toBeNull();
  });

  it("text deleted again: nothing to discard", async () => {
    render(<Inbox />);
    type("4.2.0");
    type("  ");
    await back();
    expect(asking()).toBeNull();
    expect(location.hash).toBe("#/inbox");
  });

  it("a footer button sends what was typed: Back then closes without asking", async () => {
    render(<Inbox />);
    type("4.2.0");
    fireEvent.click(screen.getByRole("button", { name: "Send answer" }));
    await back();
    expect(asking()).toBeNull();
    expect(location.hash).toBe("#/inbox");
  });
});

describe("Close with a typed answer", () => {
  it("asks too; Discard closes the panel", async () => {
    render(<Inbox />);
    type("4.2.0");
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(asking()).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    await settle();
    expect(location.hash).toBe("#/inbox");
    expect(panel()).toBeNull();
  });

  it("Escape outside the field asks; Keep editing leaves everything as it was", async () => {
    render(<Inbox />);
    type("4.2.0");
    fireEvent.keyDown(document.body, { key: "Escape" });
    expect(asking()).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Keep editing" }));
    await settle();
    expect(panel()).toBeTruthy();
    expect(location.hash).toBe("#/inbox/r/1");
  });
});

describe("the conversation's message box", () => {
  it("Back with a message typed asks to discard it", async () => {
    location.hash = "#/chat/claude-1/s1";
    await settle();
    render(<Composer live act={{ pane: "%1" }} onSend={async () => ({})} />);
    fireEvent.change(screen.getByLabelText("Message to the agent"), { target: { value: "also the docs" } });
    await back();
    expect(screen.getByRole("alertdialog", { name: "Discard your message?" })).toBeTruthy();
    expect(location.hash).toBe("#/chat/claude-1/s1");
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    await settle();
    expect(location.hash).toBe("#/inbox/r/1");
  });
});
