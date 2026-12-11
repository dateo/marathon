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
    const box = screen.getByLabelText("Message to the agent");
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
    const box = screen.getByLabelText("Message to the agent");
    fireEvent.change(box, { target: { value: "hi" } });
    fireEvent.keyDown(box, { key: "Enter", shiftKey: true });
    expect(onSend).not.toHaveBeenCalled();
    fireEvent.keyDown(box, { key: "Enter", ctrlKey: true });
    await waitFor(() => expect(onSend).toHaveBeenCalledTimes(1));
  });
});

describe("Composer files", () => {
  const photo = () => new File(["png"], "photo.png", { type: "image/png" });
  it("uploads a picked file at once and sends its path with the text", async () => {
    touchScreen(false);
    let finish;
    const onUpload = vi.fn(() => new Promise((res) => { finish = res; }));
    const onSend = vi.fn(async () => ({}));
    render(<Composer live act={act} onSend={onSend} onUpload={onUpload} canUpload />);
    fireEvent.change(screen.getByTestId("file-input"), { target: { files: [photo()] } });
    expect(onUpload).toHaveBeenCalledTimes(1);
    await screen.findByText("Uploading…");
    fireEvent.change(screen.getByLabelText("Message to the agent"), { target: { value: "What is wrong here?" } });
    expect(screen.getByRole("button", { name: "Send" }).disabled).toBe(true); // waits for the upload
    finish({ path: "/home/dev/chat-uploads/s/photo.png" });
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" }).disabled).toBe(false));
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(onSend).toHaveBeenCalledWith("What is wrong here?\n\nAttached: /home/dev/chat-uploads/s/photo.png"));
    await waitFor(() => expect(screen.queryByText("photo.png")).toBeNull());
  });

  it("takes pasted pictures, sends files without text, and shows a failed upload", async () => {
    touchScreen(false);
    const onUpload = vi.fn(async (f) => { if (f.name === "bad.pdf") throw new Error("disk full"); return { path: `/u/${f.name}` }; });
    const onSend = vi.fn(async () => ({}));
    render(<Composer live act={act} onSend={onSend} onUpload={onUpload} canUpload />);
    const box = screen.getByLabelText("Message to the agent");
    fireEvent.paste(box, { clipboardData: { items: [{ kind: "file", getAsFile: () => photo() }] } });
    fireEvent.change(screen.getByTestId("file-input"), { target: { files: [new File(["x"], "bad.pdf", { type: "application/pdf" })] } });
    await screen.findByText("disk full");
    fireEvent.click(screen.getByRole("button", { name: "Remove bad.pdf" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" }).disabled).toBe(false));
    fireEvent.keyDown(box, { key: "Enter" });
    await waitFor(() => expect(onSend).toHaveBeenCalledWith("Attached: /u/photo.png"));
  });

  it("has no file button for a relay that cannot take files", () => {
    render(<Composer live act={act} onSend={async () => ({})} onUpload={async () => ({})} canUpload={false} />);
    expect(screen.queryByRole("button", { name: "Add photos or files" })).toBeNull();
  });
});
