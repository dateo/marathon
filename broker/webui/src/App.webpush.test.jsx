import { describe, it, expect, afterEach, vi } from "vitest";
import { renderHook } from "@testing-library/react";

// Web Push and the session (lib/webpush.js): the web UI renews this browser's
// subscription once signed in, without asking for the permission, and ends it
// before signing out.

const order = [];
vi.mock("@/lib/webpush", () => ({
  pushState: vi.fn(async () => { order.push("pushState"); return { state: "on" }; }),
  disablePush: vi.fn(async () => { order.push("disablePush"); return { state: "off" }; }),
}));

const { signOut, usePushRenewal } = await import("@/App");
const webpush = await import("@/lib/webpush");

afterEach(() => { order.length = 0; vi.clearAllMocks(); vi.unstubAllGlobals(); });

describe("App and Web Push", () => {
  it("renews the subscription once signed in, not before", () => {
    const { rerender } = renderHook(({ on }) => usePushRenewal(on), { initialProps: { on: false } });
    expect(webpush.pushState).not.toHaveBeenCalled();
    rerender({ on: true });
    rerender({ on: true });
    expect(webpush.pushState).toHaveBeenCalledTimes(1);
    expect(webpush.pushState).toHaveBeenCalledWith();
  });
  it("ends this device's subscription before the sign-out, and signs out also when that fails", async () => {
    const reload = vi.fn();
    vi.stubGlobal("location", { reload, assign: vi.fn() });
    vi.stubGlobal("fetch", vi.fn(async (path) => { order.push(path); return { status: 204 }; }));
    await signOut();
    expect(order).toEqual(["disablePush", "/api/logout"]);
    expect(reload).toHaveBeenCalled();
    order.length = 0;
    webpush.disablePush.mockRejectedValueOnce(new Error("offline"));
    await signOut();
    expect(order).toEqual(["/api/logout"]);
  });
});
