import { describe, it, expect, afterEach, beforeEach, vi } from "vitest";
import { render, screen, fireEvent, cleanup, waitFor, within } from "@testing-library/react";

// Settings › Notifications on this device (Web Push, lib/webpush.js): the
// state of this browser, a reason when it cannot, and the permission asked
// only from the click on Turn on.

const KEY = "B" + "A".repeat(86); // 65 bytes, base64url
const OTHER = "B".repeat(87);
const calls = [];
let server, devices;
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  sleep: () => Promise.resolve(),
  api: vi.fn(async (path, body, method) => {
    calls.push(method ? { path, body, method } : { path, body });
    if (path === "/api/webpush") return server;
    if (path === "/api/webpush/test") return { ok: true, status: 201 };
    if (path === "/api/webpush/subscriptions") return { subscriptions: devices };
    if (method === "DELETE") { devices = devices.filter((d) => !path.endsWith(`/${d.id}`)); return null; }
    return null;
  }),
}));

const { NotificationsCard, PushDevicesCard, SettingsPage } = await import("@/pages/Settings");
const { deviceName, pushSupport } = await import("@/lib/webpush");

const bytes = (b64) => Uint8Array.from(atob(b64.replace(/-/g, "+").replace(/_/g, "/") + "="), (c) => c.charCodeAt(0));

// A browser with Web Push: a service worker container, a push manager and the
// Notification permission; current is the subscription it holds.
function fakeBrowser({ ua = "Mozilla/5.0 (X11; Linux x86_64) Chrome/140.0 Safari/537.36", secure = true, push = true,
  permission = "default", answer = "granted", subscribed = null, standalone = false } = {}) {
  const sub = (key) => ({
    endpoint: "https://fcm.googleapis.com/fcm/send/abc",
    options: { applicationServerKey: bytes(key).buffer },
    toJSON() { return { endpoint: this.endpoint, keys: { p256dh: "p256", auth: "auth" } }; },
    unsubscribe: vi.fn(async () => { b.current = null; return true; }),
  });
  const reg = { pushManager: {
    getSubscription: async () => b.current,
    subscribe: vi.fn(async (opts) => { b.current = sub(KEY); b.subscribedWith = opts; return b.current; }),
  } };
  const b = {
    current: subscribed ? sub(subscribed) : null,
    reg,
    requestPermission: vi.fn(async () => { b.permission = answer; return answer; }),
    permission,
    register: vi.fn(async () => reg),
  };
  const def = (obj, k, value) => Object.defineProperty(obj, k, { value, configurable: true, writable: true });
  def(window, "isSecureContext", secure);
  def(navigator, "userAgent", ua);
  def(navigator, "standalone", standalone);
  if (push) {
    def(window, "PushManager", function PushManager() {});
    def(window, "Notification", { get permission() { return b.permission; }, requestPermission: b.requestPermission });
    def(navigator, "serviceWorker", {
      register: b.register, get ready() { return Promise.resolve(reg); },
      getRegistration: async () => (b.current || b.register.mock.calls.length ? reg : undefined),
      addEventListener() {},
    });
  } else {
    delete window.PushManager; delete window.Notification; delete navigator.serviceWorker;
  }
  return b;
}

beforeEach(() => { server = { enabled: true, publicKey: KEY, subscriptions: 0 }; });
afterEach(() => { cleanup(); calls.length = 0; });

const state = (label) => waitFor(() => expect(screen.getByTestId("notify-state").textContent).toBe(label));

describe("pushSupport", () => {
  it("names why a browser cannot", () => {
    fakeBrowser({ secure: false });
    expect(pushSupport().reason).toMatch(/https/);
    fakeBrowser({ ua: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) Version/18.1 Mobile/15E148 Safari/604.1" });
    expect(pushSupport().reason).toMatch(/Add to Home Screen/);
    fakeBrowser({ ua: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) Mobile/15E148", standalone: true });
    expect(pushSupport()).toEqual({ ok: true, reason: "" });
    fakeBrowser({ push: false });
    expect(pushSupport().reason).toMatch(/cannot receive/);
  });
  it("deviceName", () => {
    expect(deviceName("Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) Version/18.1 Mobile/15E148 Safari/604.1")).toBe("Safari on iPhone");
    expect(deviceName("Mozilla/5.0 (Linux; Android 15) Chrome/140.0 Mobile Safari/537.36")).toBe("Chrome on Android");
    expect(deviceName("Mozilla/5.0 (Windows NT 10.0) Chrome/140.0 Safari/537.36 Edg/140.0")).toBe("Edge on Windows");
  });
});

describe("NotificationsCard", () => {
  it("iPhone in Safari: not available, says to add it to the Home Screen, offers no button", async () => {
    fakeBrowser({ ua: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) Version/18.1 Mobile/15E148 Safari/604.1" });
    render(<NotificationsCard onSignedOut={() => {}} />);
    await state("Not available");
    expect(screen.getByTestId("notify-reason").textContent).toMatch(/Home Screen \(iOS 16\.4 or later\)/);
    expect(screen.queryByRole("button")).toBeNull();
    expect(calls).toEqual([]);
  });

  it("the stack without a key: not available, with the broker's reason", async () => {
    fakeBrowser();
    server = { enabled: false, error: "Web Push is off: BROKER_WEBPUSH_PRIVATE_KEY is not set" };
    render(<NotificationsCard onSignedOut={() => {}} />);
    await state("Not available");
    expect(screen.getByTestId("notify-reason").textContent).toMatch(/BROKER_WEBPUSH_PRIVATE_KEY/);
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("blocked in the browser: says where to allow it", async () => {
    fakeBrowser({ permission: "denied" });
    render(<NotificationsCard onSignedOut={() => {}} />);
    await state("Blocked");
    expect(screen.getByTestId("notify-reason").textContent).toMatch(/site settings/);
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("off: asks for the permission only on Turn on, then subscribes with the stack's key", async () => {
    const b = fakeBrowser();
    render(<NotificationsCard onSignedOut={() => {}} />);
    await state("Off");
    expect(b.requestPermission).not.toHaveBeenCalled();
    expect(b.register).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Turn on" }));
    await state("On");
    expect(b.requestPermission).toHaveBeenCalledTimes(1);
    expect(b.register).toHaveBeenCalledWith("/sw.js", { scope: "/" });
    expect(b.subscribedWith.userVisibleOnly).toBe(true);
    expect([...b.subscribedWith.applicationServerKey]).toEqual([...bytes(KEY)]);
    expect(calls.at(-1)).toEqual({ path: "/api/webpush/subscribe",
      body: { endpoint: "https://fcm.googleapis.com/fcm/send/abc", keys: { p256dh: "p256", auth: "auth" }, device: "Chrome on Linux" } });
  });

  it("off, and the person says no: stays off with the reason, nothing sent", async () => {
    const b = fakeBrowser({ answer: "denied" });
    render(<NotificationsCard onSignedOut={() => {}} />);
    await state("Off");
    fireEvent.click(screen.getByRole("button", { name: "Turn on" }));
    await state("Blocked");
    expect(b.register).not.toHaveBeenCalled();
    expect(calls.map((c) => c.path)).toEqual(["/api/webpush"]);
  });

  it("on: renews the subscription, sends a test, turns off", async () => {
    const b = fakeBrowser({ permission: "granted", subscribed: KEY });
    render(<NotificationsCard onSignedOut={() => {}} />);
    await state("On");
    expect(calls.map((c) => c.path)).toEqual(["/api/webpush", "/api/webpush/subscribe"]);
    fireEvent.click(screen.getByRole("button", { name: "Send a test" }));
    await vi.waitFor(() => expect(calls.at(-1)).toEqual({ path: "/api/webpush/test", body: { endpoint: "https://fcm.googleapis.com/fcm/send/abc" } }));
    const sub = b.current;
    const off = screen.getByRole("button", { name: "Turn off" });
    await waitFor(() => expect(off.disabled).toBe(false)); // the test has finished
    fireEvent.click(off);
    await state("Off");
    expect(calls.at(-1)).toEqual({ path: "/api/webpush/unsubscribe", body: { endpoint: "https://fcm.googleapis.com/fcm/send/abc" } });
    expect(sub.unsubscribe).toHaveBeenCalled();
  });

  it("a subscription for an old key: dropped, off, with the reason", async () => {
    const b = fakeBrowser({ permission: "granted", subscribed: OTHER });
    const sub = b.current;
    render(<NotificationsCard onSignedOut={() => {}} />);
    await state("Off");
    expect(sub.unsubscribe).toHaveBeenCalled();
    expect(screen.getByTestId("notify-reason").textContent).toMatch(/new notification key/);
    expect(calls.map((c) => c.path)).toEqual(["/api/webpush"]);
  });
});

describe("SettingsPage", () => {
  it("shows notifications to everyone, the admin cards only to admins", async () => {
    fakeBrowser();
    render(<SettingsPage admin={false} onSignedOut={() => {}} />);
    await state("Off");
    expect(screen.getByText(/are for admins/)).toBeTruthy();
    expect(screen.queryByText("Connect a phone")).toBeNull();
    expect(calls.map((c) => c.path)).toEqual(["/api/webpush"]);
  });
});

describe("PushDevicesCard (admins)", () => {
  beforeEach(() => {
    devices = [
      { id: "id-1", user: "grace@example.org", device: "Firefox on Linux", created: new Date(Date.now() - 3600e3).toISOString(),
        lastOK: new Date(Date.now() - 60e3).toISOString() },
      { id: "id-2", user: "", device: "Safari on iPhone", created: new Date().toISOString(), lastError: "context deadline exceeded", failures: 3 },
    ];
  });
  it("lists who has notifications on which device, with the last error, and removes one after asking", async () => {
    render(<PushDevicesCard onSignedOut={() => {}} />);
    expect(await screen.findByText("Firefox on Linux")).toBeTruthy();
    expect(screen.getByText("grace@example.org")).toBeTruthy();
    expect(screen.getByText("inbox token")).toBeTruthy();
    expect(screen.getByText(/context deadline exceeded \(3 times in a row\)/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Remove Firefox on Linux of grace@example.org" }));
    // jsdom has no showModal: the open dialog counts as hidden.
    const dialog = await screen.findByRole("alertdialog", { hidden: true });
    expect(dialog.textContent).toMatch(/gets no more notifications/);
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove", hidden: true }));
    await waitFor(() => expect(screen.queryByText("Firefox on Linux")).toBeNull());
    expect(calls.find((c) => c.method === "DELETE")).toEqual({ path: "/api/webpush/subscriptions/id-1", body: undefined, method: "DELETE" });
  });
  it("is on the Settings page for admins only", async () => {
    fakeBrowser();
    render(<SettingsPage admin onSignedOut={() => {}} />);
    expect(await screen.findByText("Devices with notifications")).toBeTruthy();
    cleanup(); calls.length = 0;
    render(<SettingsPage admin={false} onSignedOut={() => {}} />);
    await state("Off");
    expect(screen.queryByText("Devices with notifications")).toBeNull();
    expect(calls.some((c) => c.path === "/api/webpush/subscriptions")).toBe(false);
  });
});
