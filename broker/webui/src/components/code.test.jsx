import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, fireEvent, cleanup, waitFor } from "@testing-library/react";
import { CodeBlock, highlight, copyText } from "@/components/code";
import { Markdown } from "@/components/markdown";

afterEach(() => { cleanup(); vi.restoreAllMocks(); });

describe("highlight", () => {
  it("uses the fence's language, with aliases", () => {
    const go = highlight('func main() { fmt.Println("hi") }', "go");
    expect(go.label).toBe("go");
    expect(go.html).toContain('class="hljs-keyword"');
    expect(go.html).toContain('class="hljs-string"');
    expect(highlight("ls -la", "sh").html).toContain("hljs-built_in");
    expect(highlight("a = 1", "toml").label).toBe("toml");
    expect(highlight("plain words", "txt").html).toBe("plain words");
  });

  it("marks the name a Go type declaration introduces", () => {
    const go = highlight("type Cursor struct {\n\tID int64\n}", "go");
    expect(go.html).toContain('<span class="hljs-keyword">type</span> <span class="hljs-title class_">Cursor</span>');
    expect(go.html).toContain('<span class="hljs-type">int64</span>');
  });

  it("detects a language when the fence names none, and escapes everything", () => {
    const yaml = highlight("services:\n  web:\n    image: nginx:1.27\n    ports:\n      - \"80:80\"\n", "");
    expect(yaml.label).toBe("yaml");
    const prose = highlight("just a sentence", "");
    expect(prose.label).toBe("text");
    expect(highlight("<script>alert(1)</script>", "").html).not.toContain("<script>");
    expect(highlight("<b>x</b>", "hcl")).toEqual({ html: "&lt;b&gt;x&lt;/b&gt;", label: "hcl" }); // unknown language: plain, labelled
  });
});

describe("CodeBlock", () => {
  it("renders through Markdown with a label and copies the raw code", async () => {
    const write = vi.fn().mockResolvedValue();
    Object.defineProperty(window, "isSecureContext", { value: true, configurable: true });
    Object.defineProperty(navigator, "clipboard", { value: { writeText: write }, configurable: true });
    const { container } = render(<Markdown text={"Run:\n\n```bash\nmake test && echo ok\n```"} />);
    expect(container.querySelector("figcaption").textContent).toContain("bash");
    expect(container.querySelector("code.hljs .hljs-built_in")).not.toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Copy the bash code" }));
    await waitFor(() => expect(write).toHaveBeenCalledWith("make test && echo ok"));
    expect(await screen.findByText("Copied")).toBeTruthy();
  });

  it("falls back to execCommand outside a secure context (plain HTTP on a VPN address)", async () => {
    Object.defineProperty(window, "isSecureContext", { value: false, configurable: true });
    document.execCommand = vi.fn().mockReturnValue(true);
    expect(await copyText("docker compose ps")).toBe(true);
    expect(document.execCommand).toHaveBeenCalledWith("copy");
    expect(document.querySelector("textarea")).toBeNull(); // cleaned up
    render(<CodeBlock code="x" lang="text" />);
    expect(screen.getByRole("button", { name: "Copy the text code" })).toBeTruthy();
  });
});
