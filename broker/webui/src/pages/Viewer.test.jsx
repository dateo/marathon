import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, waitFor } from "@testing-library/react";
import { Viewer } from "@/pages/Viewer";

function reply(status, body, headers = {}) {
  const h = new Headers(headers);
  return {
    status, ok: status < 400, statusText: "x", headers: h,
    text: async () => body, json: async () => JSON.parse(body),
    arrayBuffer: async () => new TextEncoder().encode(body).buffer,
  };
}
const serve = (r) => { globalThis.fetch = vi.fn(async () => r); };
afterEach(() => { cleanup(); vi.restoreAllMocks(); });

describe("Viewer", () => {
  it("shows text with line numbers and marks the asked line", async () => {
    serve(reply(200, Array.from({ length: 15 }, (_, i) => `row ${i + 1}`).join("\n") + "\n", { "content-type": "text/plain; charset=utf-8" }));
    const { container } = render(<Viewer agent="claude-1" path="/tmp/a.txt" line={12} />);
    await screen.findByText("row 12");
    expect(globalThis.fetch.mock.calls[0][0]).toBe("/api/file?agent=claude-1&path=%2Ftmp%2Fa.txt");
    expect(container.querySelectorAll("tr")).toHaveLength(15);
    expect(container.querySelector("#L12").getAttribute("aria-current")).toBe("true");
    expect(container.querySelector("#L11").getAttribute("aria-current")).toBeNull();
    expect(screen.getByText("/tmp/a.txt")).toBeTruthy();
  });

  it("links an HTML page to its grant and shows nothing inline", async () => {
    serve(reply(200, "<h1>secret</h1>", { "content-type": "text/plain; charset=utf-8", "x-stack-file-grant": "/files/tok/index.html" }));
    const { container } = render(<Viewer agent="claude-1" path="/tmp/index.html" line={0} />);
    const a = await screen.findByRole("link", { name: /Open page/ });
    expect(a.getAttribute("href")).toBe("/files/tok/index.html");
    expect(a.getAttribute("target")).toBe("_blank");
    expect(container.textContent).not.toContain("secret");
    expect(container.querySelector("iframe")).toBeNull();
  });

  it("says what is wrong when the host worker is missing", async () => {
    serve(reply(503, JSON.stringify({ error: "No host worker answered. Start stackctl, or stackctl serve, on the host." })));
    render(<Viewer agent="claude-1" path="/tmp/a.txt" line={0} />);
    expect((await screen.findByRole("alert")).textContent).toContain("stackctl serve");
  });

  it("shows an image", async () => {
    serve(reply(200, "png", { "content-type": "image/png" }));
    const { container } = render(<Viewer agent="claude-1" path="/tmp/a.png" line={0} />);
    await waitFor(() => expect(container.querySelector("img")).not.toBeNull());
    expect(container.querySelector("img").getAttribute("src")).toBe("/api/file?agent=claude-1&path=%2Ftmp%2Fa.png");
  });

  it("shows type and size of a binary file", async () => {
    serve(reply(200, "12345", { "content-type": "application/octet-stream" }));
    render(<Viewer agent="claude-1" path="/tmp/a.bin" line={0} />);
    expect((await screen.findByText(/Binary file/)).textContent).toContain("5 bytes");
  });

  it("goes back to sign-in on 401", async () => {
    serve(reply(401, "{}"));
    const out = vi.fn();
    render(<Viewer agent="claude-1" path="/tmp/a.txt" line={0} onSignedOut={out} />);
    await waitFor(() => expect(out).toHaveBeenCalled());
  });
});
