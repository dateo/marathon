import { useEffect, useState } from "react";
import { Code, Image } from "lucide-react";
import { CodeBlock } from "@/components/code";

// A ```mermaid fence as a diagram. Mermaid is loaded on the first diagram, so
// pages without one never fetch it. Its SVG carries a <style> element, which
// the web UI's CSP refuses inline; as an <img> from a data: URL the SVG is a
// document of its own and keeps its styles. Labels are SVG text, not HTML
// (htmlLabels off), as an image does not render HTML inside SVG everywhere.
// A diagram that does not parse shows as code with the reason.

let loading = null;
let queue = Promise.resolve();
let seq = 0;

const load = () => (loading ||= import("mermaid").then((m) => m.default));

// renderMermaid: the SVG for code, one render at a time (Mermaid keeps global state).
export function renderMermaid(code, dark) {
  const run = queue.then(async () => {
    const mermaid = await load();
    mermaid.initialize({
      startOnLoad: false, securityLevel: "strict", theme: dark ? "dark" : "neutral",
      htmlLabels: false, flowchart: { htmlLabels: false }, fontFamily: '"IBM Plex Sans", ui-sans-serif, system-ui, sans-serif',
    });
    const { svg } = await mermaid.render(`mermaid-${++seq}`, code);
    return sized(svg);
  });
  queue = run.catch(() => {});
  return run;
}

// sized: an SVG of width="100%" has no size of its own as an image; its
// viewBox gives it one, and the image then scales down to fit.
export function sized(svg) {
  const vb = /viewBox="[-\d.]+ [-\d.]+ ([\d.]+) ([\d.]+)"/.exec(svg);
  if (!vb) return svg;
  return svg.replace(/<svg([^>]*?)\swidth="[^"]*"/, "<svg$1").replace(/<svg([^>]*?)\sheight="[^"]*"/, "<svg$1")
    .replace("<svg", `<svg width="${Math.ceil(+vb[1])}" height="${Math.ceil(+vb[2])}"`);
}

const isDark = () => document.documentElement.dataset.theme === "dark";

export function MermaidBlock({ code }) {
  const [dark, setDark] = useState(isDark);
  const [out, setOut] = useState({ svg: "", error: "" });
  const [source, setSource] = useState(false);
  useEffect(() => {
    const mo = new MutationObserver(() => setDark(isDark()));
    mo.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
    return () => mo.disconnect();
  }, []);
  useEffect(() => {
    let stop = false;
    renderMermaid(code, dark)
      .then((svg) => { if (!stop) setOut({ svg, error: "" }); })
      .catch((e) => { if (!stop) setOut({ svg: "", error: String(e?.message || e).split("\n")[0] }); });
    return () => { stop = true; };
  }, [code, dark]);

  if (out.error) {
    return (
      <div className="flex min-w-0 flex-col gap-1">
        <CodeBlock code={code} lang="mermaid" />
        <p className="m-0 text-caption text-faint">The diagram could not be drawn: {out.error}</p>
      </div>
    );
  }
  if (source || !out.svg) {
    return (
      <div className="flex min-w-0 flex-col gap-1">
        <CodeBlock code={code} lang="mermaid" />
        {out.svg
          ? <button type="button" onClick={() => setSource(false)} className="inline-flex w-fit items-center gap-1 rounded-sm px-1 text-caption text-muted hover:text-fg"><Image className="size-3.5" aria-hidden />Show the diagram</button>
          : <p className="m-0 text-caption text-faint" role="status">Drawing the diagram…</p>}
      </div>
    );
  }
  return (
    <figure className="m-0 flex min-w-0 flex-col gap-1">
      <div className="overflow-x-auto rounded-md border border-line bg-surface p-3">
        <img src={`data:image/svg+xml;charset=utf-8,${encodeURIComponent(out.svg)}`} alt="Diagram" className="mx-auto block h-auto max-w-full" />
      </div>
      <figcaption>
        <button type="button" onClick={() => setSource(true)} className="inline-flex items-center gap-1 rounded-sm px-1 text-caption text-muted hover:text-fg"><Code className="size-3.5" aria-hidden />Show the source</button>
      </figcaption>
    </figure>
  );
}
