import { useCallback, useEffect, useRef, useState } from "react";

// History for layers (Mobile 3.3): the browser's and the phone's Back closes
// the topmost layer first (popover sheet, dialog, command palette, More sheet,
// side panel), then leaves the page. Every open layer is a history entry of its
// own: openLayer() pushes one with the same address, and Back past it closes
// the layer. A layer closed some other way (Escape, Close, the scrim) takes its
// entry back with it, so Back never has to be pressed for nothing.
//
// Every entry this page has seen carries a key in history.state (KEY); entries
// mirrors their order, so Back and Forward know where they land. Code that
// rewrites the address keeps history.state (replaceHash), or the entry loses
// its key and counts as a new one.

const KEY = "marathon";
const entries = []; // { key, hash, layer } in history order
let at = -1;
const open = new Map(); // key of an open layer's entry -> its close()
let seq = 0;
let installed = false;
let settling = false;
let guard = null; // { key, ask }: the entry a typed, unsent text holds (useLeaveGuard)

const newKey = () => `${Date.now().toString(36)}.${++seq}`;
const stateOf = () => (history.state && typeof history.state === "object" ? history.state : {});

// sync: after a popstate or hashchange, find the entry we are on.
function sync() {
  const s = stateOf();
  let i = s[KEY] ? entries.findIndex((e) => e.key === s[KEY]) : -1;
  if (i < 0) {
    // An entry this page has not seen: a link, location.hash = …, a reload.
    const key = s[KEY] || newKey();
    if (!s[KEY]) history.replaceState({ ...s, [KEY]: key }, "");
    entries.splice(at + 1, Infinity, { key, hash: location.hash, layer: !!s.layer });
    i = at + 1;
  }
  const dir = Math.sign(i - at);
  // Back past an entry a typed text holds: the entry comes back at once (the
  // page stays, its router reads the address it is restored to) and its
  // holder asks whether to discard the text.
  const held = guard && dir < 0 ? entries.findIndex((e) => e.key === guard.key) : -1;
  if (held > i) {
    closeAbove(held);
    const g = guard;
    const back = entries[held];
    g.key = newKey();
    history.pushState({ [KEY]: g.key }, "", back.hash || location.pathname + location.search);
    entries.splice(i + 1, Infinity, { key: g.key, hash: back.hash, layer: false });
    at = i + 1;
    g.ask();
    return;
  }
  at = i;
  entries[i].hash = location.hash;
  // Back past open layers closes them, topmost first.
  closeAbove(i);
  // The entry of a layer that is gone (closed while a page was opened from it)
  // is passed over in the direction of travel.
  if (dir && entries[i].layer && !open.has(entries[i].key)) history.go(dir);
}

// closeAbove(i): close the open layers above entry i, topmost first.
function closeAbove(i) {
  for (let j = entries.length - 1; j > i; j--) {
    const close = open.get(entries[j].key);
    if (close) { open.delete(entries[j].key); close(); }
  }
}

export function trackHistory() {
  if (installed || typeof window === "undefined") return;
  installed = true;
  window.addEventListener("popstate", sync);
  window.addEventListener("hashchange", sync);
  sync();
}

// openLayer(close): a new entry for a layer that just opened; Back calls close().
export function openLayer(close) {
  trackHistory();
  const key = newKey();
  history.pushState({ [KEY]: key, layer: 1 }, "");
  entries.splice(at + 1, Infinity, { key, hash: location.hash, layer: true });
  at += 1;
  open.set(key, close);
  return key;
}

// closeLayer(key): the layer closed by other means than Back; its entry (and
// those of layers closed with it) is taken back once the closing is done.
export function closeLayer(key) {
  if (!open.delete(key) || settling) return;
  settling = true;
  queueMicrotask(() => {
    settling = false;
    // A link chosen in the layer has already changed the address; its events
    // come later, so look where we are now.
    sync();
    let n = 0;
    while (at - n > 0 && entries[at - n].layer && !open.has(entries[at - n].key)) n++;
    if (n) history.go(-n);
  });
}

// useBackLayer(on, close): while on, the layer is a history entry and Back
// closes it. close may change between renders; the latest one is called.
export function useBackLayer(on, close) {
  const latest = useRef(close);
  latest.current = close;
  useEffect(() => {
    if (!on) return undefined;
    const key = openLayer(() => latest.current?.());
    return () => closeLayer(key);
  }, [on]);
}

// replaceHash(hash): another address for the entry we are on (moving on to
// the next request, a started session's terminal), keeping its key; the app's
// router hears it as a hashchange.
export function replaceHash(hash) {
  trackHistory();
  if (location.hash === hash) return;
  // A layer's entry that gets another address is a page's entry from now on.
  const state = { ...stateOf() };
  delete state.layer;
  history.replaceState(state, "", hash);
  if (entries[at]) { entries[at].hash = location.hash; entries[at].layer = false; }
  window.dispatchEvent(new HashChangeEvent("hashchange"));
}

// leaveTo(hash): close a page's panel or leave a child page. When the entry
// before it (under any open layers) is that page, go back to it, so Back
// afterwards does not open the panel again; else (it was opened from a link
// from elsewhere) give this entry the page's address.
export function leaveTo(hash) {
  trackHistory();
  sync();
  let base = at;
  while (base > 0 && entries[base].layer) base--;
  const prev = entries[base - 1];
  const path = (h) => (h || "").split("?")[0];
  // The page's own query (filters, the tab) may have changed since; it is still that page.
  if (prev && !prev.layer && path(prev.hash) === path(hash)) {
    // The layers gone back over are closed now, so their own closing does
    // not take an entry back a second time.
    closeAbove(base - 1);
    history.go(-(at - base + 1));
  } else replaceHash(hash);
}

// leaveBack(): what Back does from the page under the open layers: closes
// them and goes to the entry before the page (after "Discard" from a Back
// that a typed text held).
export function leaveBack() {
  trackHistory();
  sync();
  let base = at;
  while (base > 0 && entries[base].layer) base--;
  closeAbove(base - 1);
  history.go(-(at - base + 1));
}

// useLeaveGuard(on, ask): while on, the page's entry is held: Back that would
// leave it comes back to it and calls ask() (the holder asks whether to
// discard its typed text). Returns release(), which lets go at once (before
// the holder's own Discard, or once the text is sent).
export function useLeaveGuard(on, ask) {
  const latest = useRef(ask);
  latest.current = ask;
  const mine = useRef(null);
  useEffect(() => {
    if (!on) return undefined;
    trackHistory();
    let base = at;
    while (base > 0 && entries[base]?.layer) base--;
    if (!entries[base]) return undefined;
    const g = { key: entries[base].key, ask: () => latest.current?.() };
    guard = g;
    mine.current = g;
    return () => { if (guard === g) guard = null; mine.current = null; };
  }, [on]);
  return useCallback(() => { if (mine.current && guard === mine.current) guard = null; }, []);
}

// backClick(hash): the click handler of a child page's Back link (its href is
// hash, for a new tab): leaves the page as Back does, instead of stacking the
// parent on top of it again.
export function backClick(hash) {
  return (e) => {
    if (e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    leaveTo(hash);
  };
}

// useMedia(query): whether the media query matches, following changes.
export function useMedia(query) {
  const get = () => typeof matchMedia === "function" && matchMedia(query).matches;
  const [on, setOn] = useState(get);
  useEffect(() => {
    if (typeof matchMedia !== "function") return undefined;
    const mq = matchMedia(query);
    const change = () => setOn(mq.matches);
    change();
    mq.addEventListener?.("change", change);
    return () => mq.removeEventListener?.("change", change);
  }, [query]);
  return on;
}

// PHONE: the phone layout (below 640px, the tab bar) or a touch screen.
export const PHONE = "(max-width: 639.98px), (pointer: coarse)";
// NARROW: the phone band only (bp-phone), where a popover becomes a bottom sheet.
export const NARROW = "(max-width: 639.98px)";
export const isPhone = () => typeof matchMedia === "function" && matchMedia(PHONE).matches;

// For tests: forget what this page has seen.
export function resetHistoryForTests() {
  entries.length = 0; at = -1; open.clear(); settling = false; guard = null;
  if (installed) { window.removeEventListener("popstate", sync); window.removeEventListener("hashchange", sync); installed = false; }
}
