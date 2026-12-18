// The web UI's service worker (broker/webpush.go sends what it shows). It only
// shows notifications and opens the item on a tap: no fetch handler, so nothing
// is cached and every page and API request goes to the broker as before.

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
