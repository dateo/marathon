import { useEffect, useRef, useState } from "react";
import { LoaderCircle, Mic, Square } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Tip } from "@/components/ui/tooltip";
import { api } from "@/lib/api";
import { MAX_SECONDS, micProblem, toBase64, toWav16k } from "@/lib/dictation";

// The microphone button beside the chat box: tap to record, tap again to
// stop; whisper on the stack (broker transcribe.go) turns the recording into
// text, which goes into the box to read and edit before sending. Shown only
// when SPEECH_TO_TEXT is on.

let infoOnce = null; // GET /api/transcribe, once per page
export function speechInfo() {
  if (!infoOnce) infoOnce = api("/api/transcribe").catch(() => ({ on: false }));
  return infoOnce;
}
export function resetSpeechInfo() { infoOnce = null; } // tests

// onProblem: gets why dictation cannot work in this browser ("" when it can),
// for the caller to show next to it; describedBy: that text's id.
export function DictateButton({ onText, onError, disabled, onProblem, describedBy }) {
  const [on, setOn] = useState(false);
  const [state, setState] = useState("idle"); // idle | recording | working
  const [secs, setSecs] = useState(0);
  const rec = useRef(null);
  useEffect(() => { let stop = false; speechInfo().then((d) => !stop && setOn(!!(d?.web ?? d?.on))); return () => { stop = true; }; }, []);
  useEffect(() => () => { // leaving the page ends a recording and frees the microphone
    rec.current?.stream?.getTracks().forEach((t) => t.stop());
    clearInterval(rec.current?.timer);
  }, []);
  const problem = on ? micProblem() : "";
  useEffect(() => { onProblem?.(problem); }, [problem, onProblem]);
  if (!on) return null;

  const start = async () => {
    onError?.("");
    let stream;
    try { stream = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true } }); }
    catch (e) { onError?.(e?.name === "NotAllowedError" ? "The microphone is blocked for this page: allow it in the browser's site settings." : `No microphone: ${e?.message || e}`); return; }
    const chunks = [];
    const mr = new MediaRecorder(stream);
    const began = Date.now();
    mr.ondataavailable = (e) => e.data?.size && chunks.push(e.data);
    mr.onstop = async () => {
      stream.getTracks().forEach((t) => t.stop());
      clearInterval(rec.current?.timer);
      rec.current = null;
      if (Date.now() - began < 400) { setState("idle"); return; } // a tap, not a recording
      setState("working");
      try {
        const wav = await toWav16k(new Blob(chunks, { type: mr.mimeType || chunks[0]?.type || "audio/webm" }));
        const r = await api("/api/transcribe", { audio: toBase64(wav), language: "auto" });
        if (r.text) onText(r.text); else onError?.("Nothing was understood. Speak a little longer, or closer to the microphone.");
      } catch (e) { onError?.(`Not transcribed: ${e.message}`); }
      finally { setState("idle"); }
    };
    const timer = setInterval(() => {
      const s = Math.floor((Date.now() - began) / 1000);
      setSecs(s);
      if (s >= MAX_SECONDS && mr.state === "recording") mr.stop();
    }, 250);
    rec.current = { mr, stream, timer };
    setSecs(0);
    setState("recording");
    mr.start();
  };
  const stop = () => { if (rec.current?.mr?.state === "recording") rec.current.mr.stop(); };

  if (state === "recording") {
    const clock = `${Math.floor(secs / 60)}:${String(secs % 60).padStart(2, "0")}`;
    return (
      <span className="flex items-center gap-1.5">
        <span className="flex items-center gap-1 text-caption tabular-nums text-danger" aria-live="off">
          <span className="size-2 rounded-full bg-danger" aria-hidden />{clock}<span className="text-faint">/ {MAX_SECONDS / 60}:00</span>
        </span>
        <Tip label="Stop and turn into text"><Button variant="danger" size="icon" onClick={stop} aria-label={`Stop recording (${clock} of ${MAX_SECONDS / 60} minutes)`}>
          <Square className="size-3.5 fill-current" aria-hidden />
        </Button></Tip>
      </span>
    );
  }
  return (
    <Tip label={state === "working" ? "Turning the recording into text…" : "Dictate: speech to text on your stack"}>
      <Button variant="ghost" size="icon" onClick={start} disabled={disabled || !!problem || state === "working"}
        aria-label={state === "working" ? "Turning the recording into text" : "Dictate"} aria-describedby={problem ? describedBy : undefined}>
        {state === "working" ? <LoaderCircle className="animate-spin" /> : <Mic />}
      </Button>
    </Tip>
  );
}

