import { describe, it, expect, afterEach, beforeEach, vi } from "vitest";
import { render, screen, cleanup, fireEvent, waitFor, act } from "@testing-library/react";

let info = { on: true };
let answer = { text: "Bitte den Cache leeren." };
const posts = [];
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path, body) => {
    if (body) { posts.push(body); if (answer instanceof Error) throw answer; return answer; }
    return info;
  }),
}));
vi.mock("@/lib/dictation", async (orig) => ({ ...(await orig()), micProblem: () => problem, toWav16k: vi.fn(async () => new Uint8Array([82, 73, 70, 70]).buffer) }));
let problem = "";
const { DictateButton, resetSpeechInfo } = await import("@/components/dictate");

class FakeRecorder {
  constructor(stream) { this.stream = stream; this.state = "inactive"; this.mimeType = "audio/webm"; FakeRecorder.last = this; }
  start() { this.state = "recording"; }
  stop() { this.state = "inactive"; this.ondataavailable?.({ data: new Blob(["x"], { type: "audio/webm" }) }); this.onstop?.(); }
}
const track = { stop: vi.fn() };

beforeEach(() => {
  resetSpeechInfo(); info = { on: true }; answer = { text: "Bitte den Cache leeren." }; posts.length = 0; problem = "";
  globalThis.MediaRecorder = FakeRecorder;
  Object.defineProperty(globalThis.navigator, "mediaDevices", { configurable: true, value: { getUserMedia: vi.fn(async () => ({ getTracks: () => [track] })) } });
});
afterEach(() => { cleanup(); vi.useRealTimers(); });

describe("DictateButton", () => {
  it("is not there when speech to text is off", async () => {
    info = { on: false };
    const { container } = render(<DictateButton onText={() => {}} />);
    await act(async () => {});
    expect(container.innerHTML).toBe("");
  });

  it("records, stops and hands the text over", async () => {
    const onText = vi.fn();
    const now = vi.spyOn(Date, "now");
    now.mockReturnValue(1000);
    render(<DictateButton onText={onText} onError={() => {}} />);
    fireEvent.click(await screen.findByRole("button", { name: "Dictate" }));
    const stop = await screen.findByRole("button", { name: /Stop recording/ });
    now.mockReturnValue(4000);
    fireEvent.click(stop);
    await waitFor(() => expect(onText).toHaveBeenCalledWith("Bitte den Cache leeren."));
    expect(posts[0]).toEqual({ audio: "UklGRg==", language: "auto" });
    expect(track.stop).toHaveBeenCalled();
    expect(await screen.findByRole("button", { name: "Dictate" })).toBeTruthy();
    now.mockRestore();
  });

  it("says when the microphone is blocked", async () => {
    navigator.mediaDevices.getUserMedia = vi.fn(async () => { const e = new Error("denied"); e.name = "NotAllowedError"; throw e; });
    const onError = vi.fn();
    render(<DictateButton onText={() => {}} onError={onError} />);
    fireEvent.click(await screen.findByRole("button", { name: "Dictate" }));
    await waitFor(() => expect(onError).toHaveBeenCalledWith(expect.stringMatching(/blocked for this page/)));
  });

  it("is disabled where the page is not secure, and hands the reason over to be shown", async () => {
    problem = "The microphone needs HTTPS: …";
    const onProblem = vi.fn();
    render(<><DictateButton onText={() => {}} onProblem={onProblem} describedBy="why" /><p id="why">Dictation is off here: {problem}</p></>);
    const b = await screen.findByRole("button", { name: "Dictate" });
    expect(b.disabled).toBe(true);
    expect(b.title).toBe(""); // not in a tooltip a disabled button cannot show
    expect(onProblem).toHaveBeenLastCalledWith("The microphone needs HTTPS: …");
    expect(b.getAttribute("aria-describedby")).toBe("why");
  });
});
