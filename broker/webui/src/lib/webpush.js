import { api } from "@/lib/api";

// Web Push in this browser (broker/webpush.go, public/sw.js): whether it can,
// and turning it on and off. The service worker is registered only when
// someone turns notifications on, and the permission is asked only then, from
// that click.

const SW = "/sw.js";

// isIOS: an iPhone or iPad, also an iPad that calls itself a Mac.
export function isIOS(nav = navigator) {
  return /iPhone|iPad|iPod/.test(nav.userAgent || "") || (nav.platform === "MacIntel" && nav.maxTouchPoints > 1);
}

// isStandalone: opened from the Home Screen, not in a browser tab.
export function isStandalone(win = window) {
  return win.navigator?.standalone === true || !!win.matchMedia?.("(display-mode: standalone)").matches;
}

// pushSupport says whether this browser can receive Web Push, and if not, why
// in words the person can act on.
export function pushSupport(win = window) {
  if (!win.isSecureContext) {
    return { ok: false, reason: "Notifications need a secure connection. Open the web UI over https (or on this machine as localhost); over plain http browsers offer no notifications." };
  }
  const has = "serviceWorker" in win.navigator && "PushManager" in win && "Notification" in win;
  if (isIOS(win.navigator) && (!has || !isStandalone(win))) {
    return { ok: false, reason: "On iPhone and iPad, notifications work only in the web app on the Home Screen (iOS 16.4 or later): in Safari, tap Share, then Add to Home Screen, and open marathon from there." };
  }
  if (!has) return { ok: false, reason: "This browser cannot receive web notifications. Use a current Chrome, Edge, Firefox or Safari." };
  return { ok: true, reason: "" };
}

// deviceName: how Settings and the broker's log name this browser.
export function deviceName(ua = navigator.userAgent || "") {
  const browser = /Edg\//.test(ua) ? "Edge" : /Firefox\//.test(ua) ? "Firefox" : /Chrome\//.test(ua) ? "Chrome" : /Safari\//.test(ua) ? "Safari" : "Browser";
  const os = /iPhone/.test(ua) ? "iPhone" : /iPad/.test(ua) ? "iPad" : /Android/.test(ua) ? "Android" : /Mac OS X/.test(ua) ? "Mac" : /Windows/.test(ua) ? "Windows" : /Linux/.test(ua) ? "Linux" : "";
  return os ? `${browser} on ${os}` : browser;
}

function keyBytes(b64url) {
  const s = b64url.replace(/-/g, "+").replace(/_/g, "/");
  const bin = atob(s + "=".repeat((4 - (s.length % 4)) % 4));
  return Uint8Array.from(bin, (c) => c.charCodeAt(0));
}

function sameKey(sub, publicKey) {
  const k = sub?.options?.applicationServerKey;
  if (!k) return true; // the browser does not say: trust it
  const a = new Uint8Array(k), b = keyBytes(publicKey);
  return a.length === b.length && a.every((x, i) => x === b[i]);
}

async function currentSubscription(win) {
  const reg = await win.navigator.serviceWorker.getRegistration("/");
  return { reg, sub: reg ? await reg.pushManager.getSubscription() : null };
}

// pushState reads where this browser stands: "unsupported", "unavailable"
// (the broker has no key), "denied", "off" or "on", with a reason for the
// first three. An "on" subscription is sent again, so the broker has it even
// after it dropped it (a new key, a lost state folder).
export async function pushState(win = window) {
  const support = pushSupport(win);
  if (!support.ok) return { state: "unsupported", reason: support.reason };
  const server = await api("/api/webpush");
  if (!server.enabled) return { state: "unavailable", reason: server.error || "Web Push is off on this stack." };
  if (win.Notification.permission === "denied") {
    return { state: "denied", reason: "Notifications are blocked for this site. Allow them in the browser's site settings, then reload this page." };
  }
  const { sub } = await currentSubscription(win);
  if (!sub || win.Notification.permission !== "granted") return { state: "off", publicKey: server.publicKey };
  if (!sameKey(sub, server.publicKey)) {
    await sub.unsubscribe().catch(() => {}); // made for a key the stack no longer has
    return { state: "off", publicKey: server.publicKey, reason: "The stack has a new notification key: turn notifications on again." };
  }
  await api("/api/webpush/subscribe", { ...sub.toJSON(), device: deviceName(win.navigator.userAgent) });
  return { state: "on", publicKey: server.publicKey, endpoint: sub.endpoint };
}

// enablePush runs from a click: it asks for the permission first, while the
// click still counts as the person's (Safari wants that), then subscribes.
export async function enablePush(publicKey, win = window) {
  const permission = await win.Notification.requestPermission();
  if (permission !== "granted") return { state: permission === "denied" ? "denied" : "off" };
  await win.navigator.serviceWorker.register(SW, { scope: "/" });
  const reg = await win.navigator.serviceWorker.ready;
  let sub = await reg.pushManager.getSubscription();
  if (sub && !sameKey(sub, publicKey)) { await sub.unsubscribe(); sub = null; }
  if (!sub) sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: keyBytes(publicKey) });
  await api("/api/webpush/subscribe", { ...sub.toJSON(), device: deviceName(win.navigator.userAgent) });
  return { state: "on", publicKey, endpoint: sub.endpoint };
}

// disablePush ends this browser's subscription here and at the push service.
export async function disablePush(win = window) {
  const { sub } = await currentSubscription(win);
  if (sub) {
    await api("/api/webpush/unsubscribe", { endpoint: sub.endpoint });
    await sub.unsubscribe();
  }
  return { state: "off" };
}

export const testPush = (endpoint) => api("/api/webpush/test", { endpoint });

// listenForNotificationTaps: a tap on a notification while the web UI is open
// moves it to the item (the service worker sends the address).
export function listenForNotificationTaps(win = window) {
  win.navigator.serviceWorker?.addEventListener("message", (e) => {
    const hash = e.data?.type === "open" ? e.data.hash : "";
    if (typeof hash === "string" && /^#\/inbox(\/r\/[\w.:-]+)?$/.test(hash)) win.location.hash = hash;
  });
}
