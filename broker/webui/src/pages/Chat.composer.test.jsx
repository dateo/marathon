import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, fireEvent, cleanup, waitFor } from "@testing-library/react";
import { Composer } from "@/pages/Chat";

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

const act = { pane: "%1", window: "1" };
const touchScreen = (on) => vi.stubGlobal("matchMedia", (q) => ({ matches: on && q === "(pointer: coarse)" }));

describe("Composer keys", () => {
  it("Ctrl+Enter sends on a phone, where Enter is a new line", async () => {
    touchScreen(true);
    const onSend = vi.fn(async () => ({}));
    render(<Composer live act={act} onSend={onSend} />);
    const box = screen.getByLabelText("Message to Claude");
    fireEvent.change(box, { target: { value: "hello" } });
    fireEvent.keyDown(box, { key: "Enter" });
    expect(onSend).not.toHaveBeenCalled();
    fireEvent.keyDown(box, { key: "Enter", ctrlKey: true });
    await waitFor(() => expect(onSend).toHaveBeenCalledWith("hello"));
  });
  it("Ctrl+Enter and Enter send on a desktop, Shift+Enter does not", async () => {
    touchScreen(false);
    const onSend = vi.fn(async () => ({}));
    render(<Composer live act={act} onSend={onSend} />);
    const box = screen.getByLabelText("Message to Claude");
    fireEvent.change(box, { target: { value: "hi" } });
    fireEvent.keyDown(box, { key: "Enter", shiftKey: true });
    expect(onSend).not.toHaveBeenCalled();
    fireEvent.keyDown(box, { key: "Enter", ctrlKey: true });
    await waitFor(() => expect(onSend).toHaveBeenCalledTimes(1));
  });
});
