import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, waitFor, fireEvent } from "@testing-library/react";
import { Viewer, highlightLines, languageOf, listHref } from "@/pages/Viewer";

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

  it("previews an HTML page in a sandboxed frame of its grant and shows its code on demand", async () => {
    serve(reply(200, "<h1>secret</h1>", { "content-type": "text/plain; charset=utf-8", "x-stack-file-grant": "/files/tok/index.html" }));
    const { container } = render(<Viewer agent="claude-1" path="/tmp/index.html" line={0} />);
    const a = await screen.findByRole("link", { name: /Open page/ });
    expect(a.getAttribute("href")).toBe("/files/tok/index.html");
    expect(a.getAttribute("target")).toBe("_blank");
    const f = container.querySelector("iframe");
    expect(f.getAttribute("src")).toBe("/files/tok/index.html");
    expect(f.getAttribute("sandbox")).toBe("allow-scripts allow-forms allow-popups");
    expect(container.textContent).not.toContain("secret"); // never rendered on the UI's origin
    expect(screen.getByRole("radio", { name: /Preview/ }).getAttribute("aria-checked")).toBe("true");
    fireEvent.click(screen.getByRole("radio", { name: /Code/ }));
    expect(container.querySelector("iframe")).toBeNull();
    expect(container.querySelector("#L1").textContent).toContain("<h1>secret</h1>");
    expect([...container.querySelectorAll("h1")].map((h) => h.textContent)).toEqual(["claude-1 /tmp/index.html"]); // only the viewer's own
  });

  it("shows a PDF from its grant, sandboxed by the broker and not by the frame", async () => {
    serve(reply(200, "%PDF-1.7", { "content-type": "application/octet-stream", "x-stack-file-grant": "/files/tok/report.pdf" }));
    const { container } = render(<Viewer agent="claude-1" path="/tmp/report.pdf" line={0} />);
    const a = await screen.findByRole("link", { name: /Open PDF/ });
    expect(a.getAttribute("href")).toBe("/files/tok/report.pdf");
    const f = container.querySelector("iframe");
    expect(f.getAttribute("src")).toBe("/files/tok/report.pdf");
    expect(f.hasAttribute("sandbox")).toBe(false); // Chromium shows no PDF in a sandboxed frame
    expect(container.textContent).not.toContain("Binary file");
    expect(screen.queryByRole("button", { name: /Code/ })).toBeNull();
  });

  const listing = (host) => reply(200, JSON.stringify({ host, entries: [{ name: "sub", dir: true }, { name: "a.txt", size: 2048 }] }),
    { "content-type": "application/json", "x-stack-file-kind": "dir" });

  it("lists a folder that lives only in the container", async () => {
    serve(listing(""));
    render(<Viewer agent="claude-1" path="/tmp/out" line={0} />);
    expect((await screen.findByRole("link", { name: "sub/" })).getAttribute("href")).toBe("/view.html?agent=claude-1&path=%2Ftmp%2Fout%2Fsub&list=1");
    expect(screen.getByRole("link", { name: "a.txt" }).getAttribute("href")).toBe("/view.html?agent=claude-1&path=%2Ftmp%2Fout%2Fa.txt");
    expect(screen.getByText("2.0 KB")).toBeTruthy();
    expect(screen.getByRole("link", { name: ".." }).getAttribute("href")).toBe("/view.html?agent=claude-1&path=%2Ftmp&list=1");
    expect(screen.queryByRole("button", { name: /host/ })).toBeNull();
  });

  it("asks where to open a folder mapped from the host", async () => {
    const calls = [];
    globalThis.fetch = vi.fn(async (url, init) => {
      calls.push([url, init]);
      return init?.method === "POST" ? reply(204, "") : listing("/srv/repos/out");
    });
    render(<Viewer agent="claude-1" path="/r/out" line={0} />);
    expect((await screen.findByText(/mapped from the host/)).textContent).toContain("/srv/repos/out");
    expect(screen.queryByRole("link", { name: "sub/" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /file manager/ }));
    expect((await screen.findByRole("status")).textContent).toContain("Opened");
    const [url, init] = calls.find(([, i]) => i?.method === "POST");
    expect(url).toBe("/api/file/open");
    expect(JSON.parse(init.body)).toEqual({ agent: "claude-1", path: "/r/out" });
    fireEvent.click(screen.getByRole("button", { name: /List it here/ }));
    expect(await screen.findByRole("link", { name: "sub/" })).toBeTruthy();
    expect(screen.getByRole("button", { name: /Open on host/ })).toBeTruthy();
  });

  it("lists a mapped folder at once from a listing link and says why opening failed", async () => {
    globalThis.fetch = vi.fn(async (url, init) => init?.method === "POST"
      ? reply(503, JSON.stringify({ error: "The host worker is older than the broker." }))
      : listing("/srv/repos/out"));
    render(<Viewer agent="claude-1" path="/r/out" line={0} list />);
    expect(await screen.findByRole("link", { name: "sub/" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: /Open on host/ }));
    expect((await screen.findByRole("alert")).textContent).toContain("older than the broker");
  });

  it("renders Markdown and switches to its numbered code", async () => {
    serve(reply(200, "# Title\n\nSome **bold** text.\n", { "content-type": "text/plain; charset=utf-8" }));
    const { container } = render(<Viewer agent="claude-1" path="/r/README.md" line={0} />);
    expect((await screen.findByRole("heading", { name: "Title" })).tagName).toBe("H1");
    expect(container.querySelector("strong").textContent).toBe("bold");
    expect(container.querySelector("tr")).toBeNull();
    fireEvent.click(screen.getByRole("radio", { name: /Code/ }));
    expect(container.querySelectorAll("tr")).toHaveLength(3);
    expect(container.querySelector("#L1").textContent).toContain("# Title");
  });

  it("opens Markdown as code when a line is marked", async () => {
    serve(reply(200, "a\nb\nc\n", { "content-type": "text/plain; charset=utf-8" }));
    const { container } = render(<Viewer agent="claude-1" path="/r/notes.md" line={2} />);
    await waitFor(() => expect(container.querySelector("#L2")).not.toBeNull());
    expect(container.querySelector("#L2").getAttribute("aria-current")).toBe("true");
    expect(screen.getByRole("radio", { name: /Code/ }).getAttribute("aria-checked")).toBe("true");
  });

  it("has no Preview for plain text", async () => {
    serve(reply(200, "x\n", { "content-type": "text/plain; charset=utf-8" }));
    const { container } = render(<Viewer agent="claude-1" path="/r/a.go" line={0} />);
    await waitFor(() => expect(container.querySelector("#L1")).not.toBeNull());
    expect(screen.queryByRole("radio", { name: /Preview/ })).toBeNull();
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

describe("listHref", () => {
  it("goes up to the root and no further", () => {
    expect(listHref("claude-1", "/a", "..", true)).toBe("/view.html?agent=claude-1&path=%2F&list=1");
    expect(listHref("claude-1", "/", "etc", true)).toBe("/view.html?agent=claude-1&path=%2Fetc&list=1");
  });
});

describe("highlightLines", () => {
  it("closes and reopens a token that spans lines", () => {
    const lines = highlightLines("/* one\ntwo */\nx := 1", "go");
    expect(lines).toHaveLength(3);
    for (const l of lines) expect((l.match(/<span/g) || []).length).toBe((l.match(/<\/span>/g) || []).length);
    expect(lines[1]).toMatch(/^<span class="hljs-comment">two \*\/<\/span>/);
  });

  it("escapes the text", () => {
    expect(highlightLines("<b>&", "plaintext")).toEqual(["&lt;b&gt;&amp;"]);
  });
});

describe("languageOf", () => {
  it("knows names and extensions", () => {
    expect(languageOf("/r/main.go")).toBe("go");
    expect(languageOf("/r/Dockerfile")).toBe("dockerfile");
    expect(languageOf("/r/Makefile")).toBe("makefile");
    expect(languageOf("/r/site/index.HTML")).toBe("xml");
    expect(languageOf("/r/build.log")).toBe("plaintext");
  });
});
