import { describe, it, expect, afterEach, beforeEach } from "vitest";
import { useState } from "react";
import { render, screen, fireEvent, cleanup, act } from "@testing-library/react";
import { ConfirmDialog } from "@/components/ui/dialog";
import { CommandDialog, CommandInput, CommandItem, CommandList } from "@/components/ui/command";
import { HelpPopover } from "@/components/ui/popover";
import { Lightbox } from "@/components/chatmedia";
import { resetHistoryForTests, trackHistory } from "@/lib/history";

// The phone's Back (popstate) closes the topmost layer and stays on the page
// (Mobile 3.3): dialogs, the command palette, a popover's bottom sheet.
HTMLDialogElement.prototype.showModal ||= function showModal() { this.open = true; };
HTMLDialogElement.prototype.close ||= function close() { this.open = false; };
globalThis.ResizeObserver ||= class { observe() {} unobserve() {} disconnect() {} };
Element.prototype.scrollIntoView ||= function scrollIntoView() {};
const settle = () => act(() => new Promise((r) => setTimeout(r, 30)));
const back = async () => { history.back(); await settle(); };
let narrow = false;

beforeEach(async () => {
  window.matchMedia = (q) => ({ matches: narrow && /max-width: 639/.test(q), media: q, addEventListener() {}, removeEventListener() {} });
  resetHistoryForTests();
  location.hash = "#/teams";
  await settle();
  trackHistory();
});
afterEach(async () => { cleanup(); await settle(); narrow = false; delete window.matchMedia; });

function Opener({ children }) {
  const [open, setOpen] = useState(false);
  return <><button type="button" onClick={() => setOpen(true)}>Open</button>{children(open, () => setOpen(false))}</>;
}

describe("Back closes the topmost layer", () => {
  it("a dialog: Back cancels it, the page stays", async () => {
    render(<Opener>{(open, close) => <ConfirmDialog open={open} title="Delete team shop?" action="Delete team" onConfirm={close} onCancel={close}>It ends the team.</ConfirmDialog>}</Opener>);
    fireEvent.click(screen.getByRole("button", { name: "Open" }));
    expect(screen.getByRole("alertdialog", { name: "Delete team shop?" })).toBeTruthy();
    await back();
    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(location.hash).toBe("#/teams");
  });

  it("a dialog closed with Cancel takes its entry back: the next Back leaves the page as usual", async () => {
    location.hash = "#/teams/new";
    await settle();
    render(<Opener>{(open, close) => <ConfirmDialog open={open} title="Delete team shop?" action="Delete team" onConfirm={close} onCancel={close}>x</ConfirmDialog>}</Opener>);
    fireEvent.click(screen.getByRole("button", { name: "Open" }));
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    await settle();
    await back();
    expect(location.hash).toBe("#/teams");
  });

  it("the command palette", async () => {
    render(<Opener>{(open, close) => (open ? (
      <CommandDialog open onClose={close} label="Find a session"><CommandInput onCancel={close} /><CommandList><CommandItem>Fix the login</CommandItem></CommandList></CommandDialog>
    ) : null)}</Opener>);
    fireEvent.click(screen.getByRole("button", { name: "Open" }));
    expect(screen.getByRole("dialog", { name: "Find a session" })).toBeTruthy();
    await back();
    expect(screen.queryByRole("dialog", { name: "Find a session" })).toBeNull();
    expect(location.hash).toBe("#/teams");
  });

  it("a popover, which is a bottom sheet with Close on phones", async () => {
    narrow = true;
    render(<HelpPopover label="About the cache column">Share of the input read from the prompt cache.</HelpPopover>);
    fireEvent.click(screen.getByRole("button", { name: "About the cache column" }));
    const sheet = screen.getByRole("dialog", { name: "About the cache column" });
    expect(sheet.tagName).toBe("DIALOG"); // modal, over the scrim
    expect(sheet.textContent).toContain("prompt cache");
    expect(screen.getAllByRole("button", { name: "Close" })).toHaveLength(2); // header and footer
    await back();
    expect(screen.queryByRole("dialog", { name: "About the cache column" })).toBeNull();
    expect(location.hash).toBe("#/teams");
    fireEvent.click(screen.getByRole("button", { name: "About the cache column" }));
    fireEvent.click(screen.getAllByRole("button", { name: "Close" })[1]);
    expect(screen.queryByRole("dialog", { name: "About the cache column" })).toBeNull();
  });

  it("a picture at full size", async () => {
    render(<Opener>{(open, close) => <Lightbox src={open ? "/a.png" : ""} alt="Screenshot" onClose={close} />}</Opener>);
    fireEvent.click(screen.getByRole("button", { name: "Open" }));
    expect(screen.getByRole("dialog", { name: "Screenshot" })).toBeTruthy();
    await back();
    expect(screen.queryByRole("dialog", { name: "Screenshot" })).toBeNull();
  });
});
