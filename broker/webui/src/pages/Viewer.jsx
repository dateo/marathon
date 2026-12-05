import { useEffect, useMemo, useRef, useState } from "react";
import { Code2, Eye, ExternalLink, File, Folder, FolderOpen } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Markdown } from "@/components/markdown";
import { highlight } from "@/components/code";

// The file viewer: /view.html?agent=claude-1&path=/abs/file#L12. It asks the
// broker for the file (GET /api/file) and shows it by what comes back: text with
// line numbers, highlighted in its language, an image, or type and size only.
// Markdown and HTML have two views, Preview and Code. Markdown renders as React
// elements, never as HTML. An HTML page renders in a sandboxed frame of the
// broker's grant URL: an opaque origin without cookie or broker API, which only
// the UI may frame; it also opens in a tab of its own.
//
// A folder comes back as a listing. One mapped from the host asks first: list
// it here, or open it in the host's file manager (POST /api/file/open). Links
// inside a listing carry list=1 and skip that question.

function fileURL(agent, path) {
  return `/api/file?${new URLSearchParams({ agent, path })}`;
}

// listHref is the viewer link of an entry below path; a folder is listed right away.
export function listHref(agent, path, name, dir) {
  const q = new URLSearchParams({ agent, path: name === ".." ? path.replace(/\/[^/]+$/, "") || "/" : `${path.replace(/\/$/, "")}/${name}` });
  if (dir) q.set("list", "1");
  return `/view.html?${q}`;
}

async function openOnHost(agent, path) {
  const r = await fetch("/api/file/open", {
    method: "POST", credentials: "same-origin",
    headers: { "Content-Type": "application/json" }, body: JSON.stringify({ agent, path }),
  });
  if (r.ok) return null;
  try { return (await r.json()).error || r.statusText; } catch { return r.statusText; }
}

function Listing({ agent, path, res }) {
  const rows = path === "/" ? res.entries : [{ name: "..", dir: true }, ...res.entries];
  return (
    <div className="p-2">
      <table className="w-full border-collapse text-data">
        <tbody>
          {rows.map((e) => (
            <tr key={e.name} className="hover:bg-hover">
              <td className="w-px py-1 pl-2 pr-2 align-top text-muted">{e.dir ? <Folder className="size-4" aria-hidden /> : <File className="size-4" aria-hidden />}</td>
              <td className="break-all py-1 pr-3"><a href={listHref(agent, path, e.name, e.dir)} className="text-fg hover:underline" translate="no">{e.name}{e.dir && e.name !== ".." ? "/" : ""}</a></td>
              <td className="w-px whitespace-nowrap py-1 pr-2 text-right text-muted">{e.dir ? "" : size(e.size)}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {res.entries.length === 0 && <p className="m-0 px-2 py-1 text-table text-muted">Empty folder.</p>}
      {res.more && <p className="m-0 px-2 py-1 text-table text-muted">Only the first {res.entries.length} entries are shown.</p>}
    </div>
  );
}

const size = (n) => (n < 1024 ? `${n} bytes` : n < 1048576 ? `${(n / 1024).toFixed(1)} KB` : `${(n / 1048576).toFixed(1)} MB`);

// The highlight.js language of a file, by its name. Unknown names stay plain:
// guessing the language of a log or a note does more harm than good.
const BY_EXT = {
  go: "go", py: "python", js: "javascript", mjs: "javascript", cjs: "javascript", jsx: "javascript",
  ts: "typescript", tsx: "typescript", mts: "typescript", json: "json", jsonc: "json", yml: "yaml", yaml: "yaml",
  sql: "sql", diff: "diff", patch: "diff", html: "xml", htm: "xml", xml: "xml", svg: "xml", css: "css",
  md: "markdown", markdown: "markdown", ini: "ini", toml: "ini", conf: "ini", cfg: "ini", env: "bash", properties: "ini",
  sh: "bash", bash: "bash", zsh: "bash", java: "java", rs: "rust", mk: "makefile",
};
export function languageOf(path) {
  const name = String(path || "").split("/").pop();
  if (/^(Dockerfile|Containerfile)(\..*)?$/i.test(name) || /\.dockerfile$/i.test(name)) return "dockerfile";
  if (/^(GNU)?makefile$/i.test(name)) return "makefile";
  if (/^nginx.*\.conf$/i.test(name)) return "nginx";
  if (/^\.env(\..*)?$/.test(name)) return "bash";
  const ext = /\.([^.]+)$/.exec(name)?.[1]?.toLowerCase();
  return BY_EXT[ext] || "plaintext";
}

export const isMarkdown = (path) => /\.(md|markdown|mdx)$/i.test(String(path || ""));

// highlightLines: highlight.js HTML split at its newlines, each line closing
// the spans still open and the next opening them again, so a token that spans
// lines (a block comment, a string) keeps its colour on every line.
export function highlightLines(text, lang) {
  const { html } = highlight(text, lang);
  const lines = [];
  const open = [];
  let cur = "";
  for (const [tok] of html.matchAll(/<span[^>]*>|<\/span>|\n|[^<\n]+/g)) {
    if (tok === "\n") {
      lines.push(cur + "</span>".repeat(open.length));
      cur = open.join("");
    } else {
      if (tok.startsWith("<span")) open.push(tok); else if (tok === "</span>") open.pop();
      cur += tok;
    }
  }
  lines.push(cur);
  return lines;
}

function Lines({ text, lang, line, mark }) {
  const lines = useMemo(() => highlightLines(text.replace(/\n$/, ""), lang), [text, lang]);
  return (
    <table className="w-full border-collapse text-data">
      <tbody className="hljs" translate="no">
        {lines.map((l, i) => {
          const on = line === i + 1;
          return (
            <tr key={i} id={`L${i + 1}`} ref={on ? mark : null} aria-current={on ? "true" : undefined} className={on ? "bg-warning-soft" : undefined}>
              <td className="w-px select-none whitespace-nowrap pl-3 pr-4 text-right align-top text-muted">{i + 1}</td>
              {/* highlight.js escapes the text; the HTML holds only its spans */}
              <td className="whitespace-pre-wrap break-all pr-3" dangerouslySetInnerHTML={{ __html: l || "" }} />
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}

function ModeSwitch({ mode, setMode }) {
  const item = (m, Icon, word) => (
    <button type="button" onClick={() => setMode(m)} aria-pressed={mode === m}
      className={`inline-flex items-center gap-1.5 rounded-sm px-2.5 py-1 text-table focus-visible:outline-2 focus-visible:outline-focus pointer-coarse:min-h-10 ${mode === m ? "bg-brand-soft font-semibold text-fg" : "text-muted hover:bg-hover hover:text-fg"}`}>
      <Icon className="size-4" aria-hidden />{word}
    </button>
  );
  return (
    <div role="group" aria-label="View" className="inline-flex shrink-0 gap-0.5 rounded-md border border-line p-0.5">
      {item("preview", Eye, "Preview")}
      {item("code", Code2, "Code")}
    </div>
  );
}

export function Viewer({ agent, path, line, list, onSignedOut }) {
  const [res, setRes] = useState(null); // {kind: text|html|pdf|dir|image|binary|error, ...}
  const [listed, setListed] = useState(!!list); // a mapped folder: listed here instead of asking
  const [opened, setOpened] = useState(null); // {error} after Open on host
  // A marked line asks for the code; otherwise a page or a document opens rendered.
  const [mode, setMode] = useState(line ? "code" : "preview");
  const mark = useRef(null);

  useEffect(() => {
    let live = true;
    setRes(null);
    (async () => {
      try {
        const r = await fetch(fileURL(agent, path), { credentials: "same-origin" });
        if (r.status === 401) { onSignedOut?.(); return; }
        const type = (r.headers.get("content-type") || "").split(";")[0].trim().toLowerCase();
        let out;
        if (!r.ok) {
          let msg = r.statusText;
          try { msg = (await r.json()).error || msg; } catch { /* no JSON body */ }
          out = { kind: "error", status: r.status, message: msg };
        } else if (r.headers.get("x-stack-file-kind") === "dir") {
          const d = await r.json();
          out = { kind: "dir", host: d.host || "", entries: d.entries || [], more: !!d.more };
        } else if (r.headers.get("x-stack-file-grant") && type !== "text/plain") {
          // A PDF: a download here, the browser's viewer shows it from the grant.
          out = { kind: "pdf", grant: r.headers.get("x-stack-file-grant") };
          r.body?.cancel?.();
        } else if (r.headers.get("x-stack-file-grant")) {
          // The broker sends the page as text, for the code; it renders from the grant.
          out = { kind: "html", grant: r.headers.get("x-stack-file-grant"), text: await r.text() };
        } else if (type.startsWith("image/")) {
          out = { kind: "image" };
          r.body?.cancel?.(); // the <img> fetches it itself
        } else if (type === "text/plain") {
          out = { kind: "text", text: await r.text() };
        } else {
          out = { kind: "binary", type: type || "unknown", bytes: (await r.arrayBuffer()).byteLength };
        }
        if (live) setRes(out);
      } catch (e) {
        if (live) setRes({ kind: "error", message: "The broker could not be reached." });
      }
    })();
    return () => { live = false; };
  }, [agent, path]);

  const hostOpen = async () => setOpened({ error: await openOnHost(agent, path).catch(() => "The broker could not be reached.") });

  const previewable = res?.kind === "html" || (res?.kind === "text" && isMarkdown(path));
  const shown = previewable ? mode : "code";

  useEffect(() => { if (shown === "code") mark.current?.scrollIntoView?.({ block: "center" }); }, [res, shown]);

  const body = () => {
    if (!res) return <p className="m-0 p-4 text-table text-muted">Loading</p>;
    if (res.kind === "error") return <p role="alert" className="m-0 p-4 text-table text-fg">{res.message}</p>;
    if (res.kind === "image") return <div className="p-4"><img src={fileURL(agent, path)} alt={path} className="max-w-full" /></div>;
    if (res.kind === "dir" && res.host && !listed) {
      return (
        <section aria-label="Open the folder" className="mx-auto flex w-full max-w-xl flex-col gap-3 px-4 py-8 text-table">
          <p className="m-0">This folder is mapped from the host, at <span className="text-data" translate="no">{res.host}</span>. Where do you want to open it?</p>
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" onClick={() => setListed(true)}><Folder />List it here</Button>
            <Button variant="outline" onClick={hostOpen}><FolderOpen />Open in the host's file manager</Button>
          </div>
          {opened && <p role={opened.error ? "alert" : "status"} className="m-0 text-muted">{opened.error || "Opened in the file manager on the host."}</p>}
        </section>
      );
    }
    if (res.kind === "dir") return <Listing agent={agent} path={path} res={res} />;
    if (res.kind === "binary") return <p className="m-0 p-4 text-table text-muted">Binary file, {res.type}, {size(res.bytes)}. Nothing to show.</p>;
    if (res.kind === "pdf") {
      // No sandbox attribute: Chromium does not show a PDF in a sandboxed frame. The
      // grant's CSP sandbox keeps it in an opaque origin all the same.
      return <iframe title={`Preview of ${path}`} src={res.grant} referrerPolicy="no-referrer" className="block min-h-0 w-full flex-1 border-0" />;
    }
    if (shown === "preview" && res.kind === "html") {
      // No allow-same-origin: the page stays in an opaque origin, as in a tab of its own.
      return (
        <iframe title={`Preview of ${path}`} src={res.grant} sandbox="allow-scripts allow-forms allow-popups" referrerPolicy="no-referrer"
          className="block min-h-0 w-full flex-1 border-0 bg-white" />
      );
    }
    if (shown === "preview") {
      return (
        <article className="mx-auto w-full max-w-3xl px-4 py-6 text-body leading-relaxed sm:px-6">
          <Markdown text={res.text} doc />
        </article>
      );
    }
    return <Lines text={res.text} lang={languageOf(path)} line={line} mark={mark} />;
  };

  return (
    <main className="flex min-h-dvh flex-col bg-page text-fg">
      <header className="sticky top-0 z-10 flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-line bg-surface px-4 py-2 text-table">
        <span className="min-w-0 flex-1 break-all">
          <span className="text-muted" translate="no">{agent}</span> <span className="text-data" translate="no">{path}</span>
        </span>
        {previewable && <ModeSwitch mode={shown} setMode={setMode} />}
        {res?.kind === "dir" && res.host && listed && (
          <Button variant="ghost" size="sm" onClick={hostOpen} title={res.host}><FolderOpen />Open on host</Button>
        )}
        {(res?.kind === "html" || res?.kind === "pdf") && (
          <Button asChild variant="ghost" size="sm"><a href={res.grant} target="_blank" rel="noopener noreferrer"><ExternalLink />{res.kind === "pdf" ? "Open PDF" : "Open page"}</a></Button>
        )}
      </header>
      {listed && opened && <p role={opened.error ? "alert" : "status"} className="m-0 border-b border-line px-4 py-2 text-table text-muted">{opened.error || `Opened ${res?.host} in the file manager on the host.`}</p>}
      {body()}
    </main>
  );
}
