// The web UI's service worker (broker/webpush.go sends what it shows). It
// shows notifications, opens the item on a tap and renews the subscription when
// the browser replaces it: no fetch handler, so nothing is cached and every page
// and API request goes to the broker as before.

self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (event) => event.waitUntil(self.clients.claim()));

// The item's address in the web UI; anything else opens the inbox.
const itemHash = (id) => (typeof id === "string" && /^[\w.:-]{1,128}$/.test(id) ? `#/inbox/r/${id}` : "#/inbox");

self.addEventListener("push", (event) => {
  let msg = {};
  try { msg = event.data ? event.data.json() : {}; } catch { msg = {}; }
  const title = typeof msg.title === "string" && msg.title ? msg.title : "Waiting for you";
  event.waitUntil(self.registration.showNotification(title, {
    body: typeof msg.body === "string" ? msg.body : "",
    tag: typeof msg.item === "string" && msg.item ? msg.item : undefined,
    icon: "/brand/marathon-icon-192.png",
    data: { hash: itemHash(msg.item) },
  }));
});

// A tap focuses an open web UI and moves it to the item (src/main.jsx listens),
// or opens a new one there.
self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  const hash = event.notification.data?.hash || "#/inbox";
  event.waitUntil((async () => {
    const wins = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
    const app = wins.find((c) => new URL(c.url).pathname === "/");
    if (app) {
      await app.focus();
      app.postMessage({ type: "open", hash });
      return;
    }
    await self.clients.openWindow(`/${hash}`);
  })());
});

// keyBytes: the server's base64url key as bytes (as src/lib/webpush.js).
function keyBytes(b64url) {
  const s = b64url.replace(/-/g, "+").replace(/_/g, "/");
  const bin = atob(s + "=".repeat((4 - (s.length % 4)) % 4));
  return Uint8Array.from(bin, (c) => c.charCodeAt(0));
}

// The browser (or its push service) replaced or ended the subscription:
// subscribe again with the stack's key and tell the broker, which ends the old
// one and keeps its device name. Same origin, JSON, with the session cookie, as
// the web UI's own requests; signed out, nothing happens until the next start
// of the web UI (src/App.jsx syncs it).
self.addEventListener("pushsubscriptionchange", (event) => {
  event.waitUntil((async () => {
    const json = { credentials: "same-origin", headers: { "Content-Type": "application/json" } };
    const r = await fetch("/api/webpush", json);
    if (!r.ok) return;
    const server = await r.json();
    if (!server.enabled || !server.publicKey) return;
    const sub = event.newSubscription || await self.registration.pushManager.getSubscription()
      || await self.registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: keyBytes(server.publicKey) });
    await fetch("/api/webpush/subscribe", { ...json, method: "POST",
      body: JSON.stringify({ ...sub.toJSON(), oldEndpoint: event.oldSubscription?.endpoint || "" }) });
  })().catch(() => {}));
});
