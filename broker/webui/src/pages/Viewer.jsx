import { useEffect, useRef, useState } from "react";
import { ExternalLink } from "lucide-react";
import { Button } from "@/components/ui/button";

// The file viewer: /view.html?agent=claude-1&path=/abs/file#L12. It asks the
// broker for the file (GET /api/file) and shows it by what comes back: text with
// line numbers, an image, an HTML page as a link (the broker's grant URL, which
// opens in a tab of its own: it must not be framed) or type and size only.

function fileURL(agent, path) {
  return `/api/file?${new URLSearchParams({ agent, path })}`;
}

const size = (n) => (n < 1024 ? `${n} bytes` : n < 1048576 ? `${(n / 1024).toFixed(1)} KB` : `${(n / 1048576).toFixed(1)} MB`);

export function Viewer({ agent, path, line, onSignedOut }) {
  const [res, setRes] = useState(null); // {kind: text|html|image|binary|error, ...}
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
        } else if (r.headers.get("x-stack-file-grant")) {
          out = { kind: "html", grant: r.headers.get("x-stack-file-grant") };
          r.body?.cancel?.(); // the page itself opens from the grant, not from here
        } else if (type.startsWith("image/")) {
          out = { kind: "image" };
          r.body?.cancel?.(); // the <img> fetches it itself (the CSP has no blob: for images)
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

  useEffect(() => { mark.current?.scrollIntoView?.({ block: "center" }); }, [res]);

  const body = () => {
    if (!res) return <p className="m-0 p-4 text-table text-muted">Loading</p>;
    if (res.kind === "error") return <p role="alert" className="m-0 p-4 text-table text-fg">{res.message}</p>;
    if (res.kind === "html") {
      return (
        <div className="p-4">
          <p className="m-0 mb-3 text-table text-muted">This is a web page. It opens in a tab of its own, sandboxed, with its scripts running.</p>
          <Button asChild><a href={res.grant} target="_blank" rel="noopener noreferrer"><ExternalLink />Open page</a></Button>
        </div>
      );
    }
    if (res.kind === "image") return <div className="p-4"><img src={fileURL(agent, path)} alt={path} className="max-w-full" /></div>;
    if (res.kind === "binary") return <p className="m-0 p-4 text-table text-muted">Binary file, {res.type}, {size(res.bytes)}. Nothing to show.</p>;
    const lines = res.text.replace(/\n$/, "").split("\n");
    return (
      <table className="w-full border-collapse text-data">
        <tbody>
          {lines.map((l, i) => {
            const on = line === i + 1;
            return (
              <tr key={i} id={`L${i + 1}`} ref={on ? mark : null} aria-current={on ? "true" : undefined} className={on ? "bg-warning-soft" : undefined}>
                <td className="select-none whitespace-nowrap px-3 text-right align-top text-muted">{i + 1}</td>
                <td className="whitespace-pre-wrap break-all pr-3">{l}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
    );
  };

  return (
    <main className="min-h-dvh bg-page text-fg">
      <header className="sticky top-0 border-b border-line bg-surface px-4 py-2 text-table">
        <span className="text-muted" translate="no">{agent}</span> <span className="text-data" translate="no">{path}</span>
      </header>
      {body()}
    </main>
  );
}
