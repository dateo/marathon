import { describe, it, expect, afterEach, vi } from "vitest";
import { api } from "@/lib/api";

afterEach(() => { vi.restoreAllMocks(); });

describe("api", () => {
  it("sends PATCH and DELETE as JSON (the broker refuses other modifying requests)", async () => {
    const calls = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (path, opts) => { calls.push([path, opts]); return new Response(null, { status: 204 }); });
    await api("/x", { a: 1 }, "PATCH");
    await api("/x", undefined, "DELETE");
    expect(calls[0][1].method).toBe("PATCH");
    expect(calls[0][1].body).toBe('{"a":1}');
    expect(calls[1][1].method).toBe("DELETE");
    expect(calls[1][1].headers["Content-Type"]).toBe("application/json");
  });
});
