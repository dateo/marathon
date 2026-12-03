import { describe, it, expect } from "vitest";
import { encodeWav, micProblem, toBase64 } from "@/lib/dictation";

describe("dictation", () => {
  it("writes a 16 kHz mono 16-bit WAV", () => {
    const wav = encodeWav(new Float32Array([0, 1, -1, 2]), 16000);
    const v = new DataView(wav);
    const tag = (at) => String.fromCharCode(...new Uint8Array(wav, at, 4));
    expect([tag(0), tag(8), tag(12), tag(36)]).toEqual(["RIFF", "WAVE", "fmt ", "data"]);
    expect(wav.byteLength).toBe(44 + 8);
    expect([v.getUint16(22, true), v.getUint32(24, true), v.getUint16(34, true), v.getUint32(40, true)]).toEqual([1, 16000, 16, 8]);
    expect([v.getInt16(44, true), v.getInt16(46, true), v.getInt16(48, true), v.getInt16(50, true)]).toEqual([0, 32767, -32768, 32767]); // clipped
  });

  it("encodes large buffers to base64 in chunks", () => {
    const bytes = new Uint8Array(200000).map((_, i) => i % 251);
    const b64 = toBase64(bytes.buffer);
    expect(Uint8Array.from(atob(b64), (c) => c.charCodeAt(0))).toEqual(bytes);
  });

  it("says why the microphone cannot be used", () => {
    const ok = { isSecureContext: true, navigator: { mediaDevices: { getUserMedia() {} } }, MediaRecorder: function MediaRecorder() {} };
    expect(micProblem(ok)).toBe("");
    expect(micProblem({ ...ok, isSecureContext: false })).toMatch(/needs HTTPS/);
    expect(micProblem({ ...ok, MediaRecorder: undefined })).toMatch(/cannot record/);
  });
});
