import { useEffect, useRef } from "react";

// Live updates from the broker (/api/events, Server-Sent Events): it says
// what changed (activity, host, sessions, artifacts) and the pages fetch it at once
// instead of at their next poll. One stream per browser tab, opened on the
// first subscription; it reconnects by itself. Without EventSource (older
// browsers, tests) nothing arrives and the pages poll as before.

const subs = new Map(); // topic -> Set(fn)
let source = null;
let connected = false;

function open() {
  if (source || typeof EventSource !== "function") return;
  source = new EventSource("/api/events");
  source.addEventListener("hello", () => { connected = true; });
  source.onerror = () => { connected = false; };
  for (const topic of ["activity", "host", "sessions", "artifacts"]) {
    source.addEventListener(topic, (e) => {
      let data = "";
      try { data = JSON.parse(e.data); } catch { /* not JSON */ }
      for (const fn of subs.get(topic) || []) fn(data);
    });
  }
}

// eventsLive: whether the stream is up, so a page may poll less often.
export const eventsLive = () => connected;

export function onEvent(topic, fn) {
  open();
  if (!subs.has(topic)) subs.set(topic, new Set());
  subs.get(topic).add(fn);
  return () => subs.get(topic).delete(fn);
}

// useEvent calls fn on each event of topic, at most every `gap` ms (a burst
// becomes one call at its end), with the latest fn.
export function useEvent(topic, fn, gap = 300) {
  const latest = useRef(fn);
  latest.current = fn;
  useEffect(() => {
    let t = null, last = "";
    const off = onEvent(topic, (data) => {
      last = data;
      if (t) return;
      t = setTimeout(() => { t = null; latest.current(last); }, gap);
    });
    return () => { off(); clearTimeout(t); };
  }, [topic, gap]);
}

// waitEvent resolves on the next event of topic, or after ms.
export function waitEvent(topic, ms) {
  return new Promise((resolve) => {
    let off = () => {};
    const t = setTimeout(() => { off(); resolve(false); }, ms);
    off = onEvent(topic, () => { clearTimeout(t); off(); resolve(true); });
  });
}
