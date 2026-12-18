import { useSyncExternalStore } from "react";

// Whether the session broker answers, for the outage banner and every region
// that would otherwise show its own error (dateo Banner: page-wide conditions
// come from the app's connection store). App's inbox loop sets it; it also
// registers how to try again at once (the banner's Retry).
let connected = true;
let retry = () => {};
const subs = new Set();

export function setConnected(v) {
  if (v === connected) return;
  connected = v;
  for (const fn of subs) fn();
}
export const isConnected = () => connected;
export function onRetry(fn) { retry = fn; }
export function retryNow() { retry(); }

const subscribe = (fn) => { subs.add(fn); return () => subs.delete(fn); };
export function useConnected() {
  return useSyncExternalStore(subscribe, () => connected, () => true);
}
