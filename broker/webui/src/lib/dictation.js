// Dictation in the browser: a recording (whatever MediaRecorder makes: WebM,
// MP4) becomes 16 kHz mono 16-bit WAV here, the format whisper reads, so the
// stack needs no converter. 16 kHz WAV is 32 KB a second.

export const RATE = 16000;
export const MAX_SECONDS = 240; // the broker takes about 4 minutes

// encodeWav: mono float samples (-1..1) as a 16-bit PCM WAV file.
export function encodeWav(samples, rate = RATE) {
  const buf = new ArrayBuffer(44 + samples.length * 2);
  const v = new DataView(buf);
  const str = (at, s) => { for (let i = 0; i < s.length; i++) v.setUint8(at + i, s.charCodeAt(i)); };
  str(0, "RIFF"); v.setUint32(4, 36 + samples.length * 2, true); str(8, "WAVE");
  str(12, "fmt "); v.setUint32(16, 16, true); v.setUint16(20, 1, true); v.setUint16(22, 1, true);
  v.setUint32(24, rate, true); v.setUint32(28, rate * 2, true); v.setUint16(32, 2, true); v.setUint16(34, 16, true);
  str(36, "data"); v.setUint32(40, samples.length * 2, true);
  for (let i = 0; i < samples.length; i++) {
    const s = Math.max(-1, Math.min(1, samples[i]));
    v.setInt16(44 + i * 2, s < 0 ? s * 0x8000 : s * 0x7fff, true);
  }
  return buf;
}

// toBase64: an ArrayBuffer as base64, in chunks (a spread of megabytes into
// String.fromCharCode would overflow the stack).
export function toBase64(buf) {
  const bytes = new Uint8Array(buf);
  let s = "";
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000));
  return btoa(s);
}

// toWav16k: a recorded Blob as 16 kHz mono WAV, decoded and resampled by the
// browser's own audio engine.
export async function toWav16k(blob) {
  const AC = window.AudioContext || window.webkitAudioContext;
  const ctx = new AC();
  let decoded;
  try { decoded = await ctx.decodeAudioData(await blob.arrayBuffer()); } finally { ctx.close?.(); }
  const frames = Math.max(1, Math.ceil(decoded.duration * RATE));
  const off = new OfflineAudioContext(1, frames, RATE);
  const src = off.createBufferSource();
  src.buffer = decoded;
  src.connect(off.destination);
  src.start();
  const out = await off.startRendering();
  return encodeWav(out.getChannelData(0), RATE);
}

// micProblem: why the microphone cannot be used here, or "" when it can.
// Browsers give it only to secure pages (HTTPS, or localhost).
export function micProblem(win = typeof window === "undefined" ? undefined : window) {
  if (!win) return "No browser.";
  if (!win.isSecureContext) return "The microphone needs HTTPS: open the web UI through its https:// address (or on localhost).";
  if (!win.navigator?.mediaDevices?.getUserMedia || typeof win.MediaRecorder !== "function") return "This browser cannot record audio.";
  return "";
}
