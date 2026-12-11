import { useMemo, useState } from "react";
import { Check, Copy } from "lucide-react";
import hljs from "highlight.js/lib/core";
import bash from "highlight.js/lib/languages/bash";
import shell from "highlight.js/lib/languages/shell";
import go from "highlight.js/lib/languages/go";
import python from "highlight.js/lib/languages/python";
import javascript from "highlight.js/lib/languages/javascript";
import typescript from "highlight.js/lib/languages/typescript";
import json from "highlight.js/lib/languages/json";
import yaml from "highlight.js/lib/languages/yaml";
import dockerfile from "highlight.js/lib/languages/dockerfile";
import sql from "highlight.js/lib/languages/sql";
import diff from "highlight.js/lib/languages/diff";
import xml from "highlight.js/lib/languages/xml";
import css from "highlight.js/lib/languages/css";
import markdown from "highlight.js/lib/languages/markdown";
import ini from "highlight.js/lib/languages/ini";
import makefile from "highlight.js/lib/languages/makefile";
import java from "highlight.js/lib/languages/java";
import rust from "highlight.js/lib/languages/rust";
import nginx from "highlight.js/lib/languages/nginx";
import plaintext from "highlight.js/lib/languages/plaintext";

// Code blocks in Claude's messages: highlighted in their language (highlight.js
// marks tokens with classes, styled in index.css from the dateo tokens, so the
// strict CSP holds), with a copy button that also works over plain HTTP.

const LANGS = { bash, shell, go, python, javascript, typescript, json, yaml, dockerfile, sql, diff, xml, css, markdown, ini, makefile, java, rust, nginx, plaintext };
for (const [name, lang] of Object.entries(LANGS)) hljs.registerLanguage(name, lang);
// Fence names highlight.js does not know under that name.
hljs.registerAliases(["text", "txt", "plain", "output", "log", "none"], { languageName: "plaintext" });
hljs.registerAliases(["env", "dotenv", "zsh", "sh"], { languageName: "bash" });
hljs.registerAliases(["jsonc", "json5"], { languageName: "json" });
hljs.registerAliases(["toml", "properties", "conf"], { languageName: "ini" });
hljs.registerAliases(["golang"], { languageName: "go" });

// Languages tried when a fence names none.
const AUTO = ["bash", "go", "python", "javascript", "typescript", "json", "yaml", "dockerfile", "sql", "diff", "xml", "css", "ini", "makefile"];
const MAX_HIGHLIGHT = 60000; // larger blocks are shown as they are

const escape = (s) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");

// refine marks what highlight.js leaves plain in Go: the name a type
// declaration introduces (type Cursor struct), as other languages' class names.
function refine(html, language) {
  if (language !== "Go") return html;
  return html.replace(/(<span class="hljs-keyword">type<\/span>\s+)([A-Za-z_][A-Za-z0-9_]*)/g, '$1<span class="hljs-title class_">$2</span>');
}

// highlight returns HTML (escaped by highlight.js) and the label to show.
export function highlight(code, lang) {
  const want = (lang || "").trim().toLowerCase();
  if (code.length > MAX_HIGHLIGHT) return { html: escape(code), label: want || "text" };
  if (want) {
    const known = hljs.getLanguage(want);
    if (!known) return { html: escape(code), label: want };
    const r = hljs.highlight(code, { language: want, ignoreIllegals: true });
    return { html: refine(r.value, known.name), label: want === "plaintext" ? "text" : want };
  }
  const r = hljs.highlightAuto(code, AUTO);
  if (r.language && r.relevance >= 3) return { html: refine(r.value, hljs.getLanguage(r.language)?.name), label: r.language };
  return { html: escape(code), label: "text" };
}

// copyText: the Clipboard API where the page is a secure context (https or
// localhost), else a selected textarea and execCommand, which also works on a
// phone reaching the stack over plain HTTP on a VPN address.
export async function copyText(text) {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch { /* fall back below */ }
  const ta = document.createElement("textarea");
  ta.value = text;
  ta.setAttribute("readonly", "");
  ta.className = "fixed left-0 top-0 h-px w-px opacity-0";
  document.body.appendChild(ta);
  ta.focus();
  ta.select();
  ta.setSelectionRange(0, text.length);
  let ok = false;
  try { ok = document.execCommand("copy"); } catch { ok = false; }
  ta.remove();
  return ok;
}

export function CodeBlock({ code, lang, compact = false }) {
  const [copied, setCopied] = useState(""); // "" | "ok" | "failed"
  const { html, label } = useMemo(() => highlight(code, lang), [code, lang]);
  const copy = async () => {
    const ok = await copyText(code);
    setCopied(ok ? "ok" : "failed");
    setTimeout(() => setCopied(""), 1800);
  };
  return (
    <figure className="m-0 min-w-0 overflow-hidden rounded-md border border-line bg-sunken">
      <figcaption className="flex items-center justify-between gap-2 border-b border-line py-0.5 pl-3 pr-1 text-caption text-muted">
        <span className="font-mono" translate="no">{label}</span>
        <button type="button" onClick={copy} aria-label={`Copy the ${label} code`}
          className="inline-flex items-center gap-1 rounded-sm px-2 py-1 text-caption text-muted hover:bg-hover hover:text-fg focus-visible:outline-2 focus-visible:outline-focus pointer-coarse:min-h-10">
          {copied === "ok" ? <Check className="size-3.5 text-success" aria-hidden /> : <Copy className="size-3.5" aria-hidden />}
          <span aria-live="polite">{copied === "ok" ? "Copied" : copied === "failed" ? "Select and copy" : "Copy"}</span>
        </button>
      </figcaption>
      <pre className={`m-0 overflow-x-auto text-data leading-relaxed ${compact ? "max-h-60 overflow-y-auto p-2" : "p-3"}`} translate="no">
        <code className="hljs" dangerouslySetInnerHTML={{ __html: html }} />
      </pre>
    </figure>
  );
}
