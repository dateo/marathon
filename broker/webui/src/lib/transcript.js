import { useCallback, useEffect, useRef, useState } from "react";
import { api, SignedOut } from "@/lib/api";

// A session's conversation (GET /api/chat), for the chat and the session pane
// beside the terminal. Polls the transcript from the cursor on and merges what was appended.
export function useTranscript(agent, session, interval, onSignedOut) {
  const [state, setState] = useState({ entries: [], loaded: false, more: false, error: "" });
  const cursor = useRef(0);
  const load = useCallback(async () => {
    try {
      const d = await api(`/api/chat?agent=${encodeURIComponent(agent)}&session=${encodeURIComponent(session)}&cursor=${cursor.current}`);
      const fresh = cursor.current === 0 || d.reset;
      cursor.current = d.cursor;
      setState((s) => ({
        entries: fresh ? d.entries || [] : (d.entries?.length ? [...s.entries, ...d.entries] : s.entries),
        loaded: true, more: fresh ? d.more : s.more, error: "",
      }));
    } catch (e) {
      if (e instanceof SignedOut) { onSignedOut(); return; }
      setState((s) => ({ ...s, loaded: true, error: e.message }));
    }
  }, [agent, session, onSignedOut]);
  useEffect(() => { cursor.current = 0; setState({ entries: [], loaded: false, more: false, error: "" }); }, [agent, session]);
  useEffect(() => {
    let stop = false, t;
    const tick = async () => { await load(); if (!stop) t = setTimeout(tick, interval); };
    tick();
    return () => { stop = true; clearTimeout(t); };
  }, [load, interval]);
  return { ...state, refresh: load };
}
