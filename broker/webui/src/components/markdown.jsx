import { createContext, useContext } from "react";
import { CodeBlock } from "@/components/code";
import { MermaidBlock } from "@/components/mermaid";
import { portLinkHref } from "@/lib/agentlinks";

// Markdown as Claude writes it, rendered as React elements (never as HTML):
// paragraphs (single line breaks kept), headings, nested "-"/"1." lists,
// GFM tables, block quotes, rules, ``` fences (```mermaid as a diagram,
// components/mermaid.jsx); inline `code`, **bold**,
// *italic*, ~~strike~~, [links](https://…) and bare https URLs. In an
// agent's text, links to the agent's own machine open through the broker
// (portLinkHref).

// The agent whose text this is; "" for text of no agent.
const LinkAgent = createContext("");

const FENCE = /^(\s*)(`{3,}|~{3,})\s*([^`\s]*)/;
const HR = /^\s{0,3}([-*_])(?:\s*\1){2,}\s*$/;
const HEADING = /^\s{0,3}(#{1,6})\s+(.*?)(?:\s+#+)?\s*$/;
const QUOTE = /^\s{0,3}>\s?(.*)$/;
const ITEM = /^(\s*)([-*+•]|\d{1,3}[.)])(?:\s+(.*)|\s*)$/;
const DELIM = /^\s*\|?\s*:?-+:?\s*(?:\|\s*:?-+:?\s*)*\|?\s*$/;

const indentOf = (l) => l.match(/^\s*/)[0].replace(/\t/g, "    ").length;
const blank = (l) => !l.trim();

// Cells of a table row: split on "|" except escaped ones and those in `code`.
export function splitCells(line) {
  let s = line.trim();
  if (s.startsWith("|")) s = s.slice(1);
  if (s.endsWith("|") && !s.endsWith("\\|")) s = s.slice(0, -1);
  const cells = [];
  let cur = "", code = false;
  for (let i = 0; i < s.length; i++) {
    const c = s[i];
    if (c === "\\" && s[i + 1] === "|") { cur += "|"; i++; continue; }
    if (c === "`") code = !code;
    if (c === "|" && !code) { cells.push(cur.trim()); cur = ""; continue; }
    cur += c;
  }
  cells.push(cur.trim());
  return cells;
}

function tableStart(lines, i) {
  const head = lines[i], delim = lines[i + 1];
  if (!head || !delim || !head.includes("|") || !delim.includes("-") || !DELIM.test(delim)) return false;
  if (!delim.includes("|") && !head.trim().startsWith("|")) return false;
  return splitCells(head).length === splitCells(delim).length || head.trim().startsWith("|");
}

// Does line i start a block other than a paragraph (so it ends one)?
const startsBlock = (lines, i) =>
  FENCE.test(lines[i]) || HEADING.test(lines[i]) || HR.test(lines[i]) || QUOTE.test(lines[i]) || ITEM.test(lines[i]) || tableStart(lines, i);

export function parseBlocks(lines) {
  const out = [];
  let i = 0;
  while (i < lines.length) {
    const l = lines[i];
    if (blank(l)) { i++; continue; }
    let m;
    if ((m = l.match(FENCE))) {
      const close = new RegExp(`^\\s*${m[2][0] === "`" ? "`" : "~"}{${m[2].length},}\\s*$`);
      const body = [];
      for (i++; i < lines.length && !close.test(lines[i]); i++) body.push(lines[i].slice(Math.min(m[1].length, indentOf(lines[i]))));
      out.push({ t: "code", lang: m[3], text: body.join("\n") });
      i++;
      continue;
    }
    if (HR.test(l)) { out.push({ t: "hr" }); i++; continue; }
    if ((m = l.match(HEADING))) { out.push({ t: "h", level: m[1].length, text: m[2] }); i++; continue; }
    if (tableStart(lines, i)) {
      const head = splitCells(l);
      const align = splitCells(lines[i + 1]).map((d) => (d.endsWith(":") ? (d.startsWith(":") ? "center" : "right") : "left"));
      const rows = [];
      for (i += 2; i < lines.length && !blank(lines[i]) && lines[i].includes("|"); i++) rows.push(splitCells(lines[i]));
      const n = Math.max(head.length, align.length);
      const fit = (r) => Array.from({ length: n }, (_, k) => r[k] ?? "");
      out.push({ t: "table", head: fit(head), align: fit(align).map((a) => a || "left"), rows: rows.map(fit) });
      continue;
    }
    if (QUOTE.test(l)) {
      const body = [];
      for (; i < lines.length && !blank(lines[i]) && (QUOTE.test(lines[i]) || !startsBlock(lines, i)); i++) {
        const q = lines[i].match(QUOTE);
        body.push(q ? q[1] : lines[i]);
      }
      out.push({ t: "quote", children: parseBlocks(body) });
      continue;
    }
    if ((m = l.match(ITEM))) { i = parseList(lines, i, out); continue; }
    const para = [];
    for (; i < lines.length && !blank(lines[i]) && (para.length === 0 || !startsBlock(lines, i)); i++) para.push(lines[i].trim());
    out.push({ t: "p", lines: para });
  }
  return out;
}

// A list from line i on: items at the first item's indent; deeper lines belong
// to the current item (nested lists, continuation, code); one blank line
// between items keeps the list going.
function parseList(lines, i, out) {
  const first = lines[i].match(ITEM);
  const base = indentOf(lines[i]);
  const ordered = /\d/.test(first[2]);
  const list = { t: "list", ordered, start: ordered ? parseInt(first[2], 10) : 1, items: [] };
  let item = null;
  while (i < lines.length) {
    const l = lines[i];
    if (blank(l)) {
      // The list goes on if the next line is an item of it or indented under one.
      let j = i + 1;
      while (j < lines.length && blank(lines[j])) j++;
      if (j >= lines.length) { i = j; break; }
      const nm = lines[j].match(ITEM);
      const sameList = nm && indentOf(lines[j]) <= base + 1 && /\d/.test(nm[2]) === ordered;
      if (sameList || (item && indentOf(lines[j]) > base && !nm) || (item && nm && indentOf(lines[j]) > base + 1)) {
        if (item) item.sub.push("");
        i++;
        continue;
      }
      break;
    }
    const m = l.match(ITEM);
    const ind = indentOf(l);
    if (m && ind <= base + 1) {
      if (/\d/.test(m[2]) !== ordered) break; // another kind of list starts
      item = { head: m[3] ? [m[3].trim()] : [], sub: [] };
      list.items.push(item);
      i++;
      continue;
    }
    if (ind > base + 1 && item) { item.sub.push(l); i++; continue; }
    // A line without indent right after an item continues its text, unless it starts a block.
    if (item && !startsBlock(lines, i) && item.sub.length === 0) { item.head.push(l.trim()); i++; continue; }
    break;
  }
  for (const it of list.items) {
    const lead = Math.min(...it.sub.filter((s) => !blank(s)).map(indentOf));
    it.children = parseBlocks(it.sub.map((s) => s.slice(Number.isFinite(lead) ? lead : 0)));
  }
  list.items = list.items.filter((it) => it.head.length || it.children.length);
  if (list.items.length) out.push(list);
  return i;
}

// ---- inline -----------------------------------------------------------------

const INLINE = new RegExp([
  /(`+)([^`]|[^`][\s\S]*?[^`])\1(?!`)/.source, // 1,2 code
  /\*\*(?=\S)([\s\S]+?)(?<=\S)\*\*/.source, // 3 bold
  /__(?=\S)([\s\S]+?)(?<=\S)__(?!\w)/.source, // 4 bold
  /~~(?=\S)([\s\S]+?)(?<=\S)~~/.source, // 5 strike
  /\[([^\]\n]+)\]\(((?:https?:\/\/|mailto:)[^\s)]+)\)/.source, // 6,7 link
  /(?<![\w*])\*(?=[^\s*])([^*\n]+?)(?<=[^\s*])\*(?![\w*])/.source, // 8 italic
  /(?<![\w_])_(?=[^\s_])([^_\n]+?)(?<=[^\s_])_(?![\w_])/.source, // 9 italic
  /(https?:\/\/[^\s<>()`]*[^\s<>()`.,;:!?'"*])/.source, // 10 bare URL
  /\\([\\`*_{}[\]()#+\-.!|>~])/.source, // 11 escape
].join("|"), "g");

const LINK = "text-brand underline decoration-brand/40 underline-offset-2 hover:decoration-brand break-words";

export function Inline({ text }) {
  const agent = useContext(LinkAgent);
  const s = String(text ?? "");
  const parts = [];
  let last = 0, k = 0;
  for (const m of s.matchAll(INLINE)) {
    if (m.index > last) parts.push(s.slice(last, m.index));
    const key = k++;
    if (m[2] !== undefined) parts.push(<code key={key} className="rounded-sm bg-sunken px-1 text-data break-words">{m[2].replace(/^ (.*) $/, "$1")}</code>);
    else if (m[3] !== undefined || m[4] !== undefined) parts.push(<strong key={key} className="font-semibold"><Inline text={m[3] ?? m[4]} /></strong>);
    else if (m[5] !== undefined) parts.push(<del key={key}><Inline text={m[5]} /></del>);
    else if (m[6] !== undefined) parts.push(<a key={key} href={portLinkHref(m[7], agent)} target="_blank" rel="noopener noreferrer" className={LINK}><Inline text={m[6]} /></a>);
    else if (m[8] !== undefined || m[9] !== undefined) parts.push(<em key={key}><Inline text={m[8] ?? m[9]} /></em>);
    else if (m[10] !== undefined) parts.push(<a key={key} href={portLinkHref(m[10], agent)} target="_blank" rel="noopener noreferrer" className={`${LINK} break-all`}>{m[10]}</a>);
    else parts.push(m[11]);
    last = m.index + m[0].length;
  }
  if (last < s.length) parts.push(s.slice(last));
  return parts;
}

// ---- blocks -----------------------------------------------------------------

const ALIGN = { left: "text-left", center: "text-center", right: "text-right" };

// A document (the file viewer) gets real h1 to h6 at document sizes; a chat
// message (the conversation, the inbox panel) a smaller step of the same
// hierarchy, as headings inside a message.
const DOC_HEADING = {
  1: "mt-4 border-b border-line pb-2 text-[26px] leading-tight first:mt-0",
  2: "mt-4 border-b border-line pb-1.5 text-[20px] leading-snug first:mt-0",
  3: "mt-3 text-[17px] first:mt-0",
};
const CHAT_HEADING = {
  1: "mt-2 border-b border-line pb-1 text-[17px] leading-snug first:mt-0",
  2: "mt-2 text-[16px] leading-snug first:mt-0",
  3: "mt-1.5 text-[15px] first:mt-0",
};

function Block({ b, doc }) {
  switch (b.t) {
    case "code":
      return b.lang.toLowerCase() === "mermaid" ? <MermaidBlock code={b.text} /> : <CodeBlock code={b.text} lang={b.lang} />;
    case "hr":
      return <hr className="m-0 border-0 border-t border-line" />;
    case "h":
      if (doc) {
        const H = `h${Math.min(6, b.level)}`;
        return <H className={`m-0 font-semibold text-fg ${DOC_HEADING[b.level] || "mt-2 text-[15px] first:mt-0"}`}><Inline text={b.text} /></H>;
      }
      return <p role="heading" aria-level={Math.min(6, b.level + 2)} className={`m-0 font-semibold text-fg ${CHAT_HEADING[b.level] || "mt-1 first:mt-0"}`}><Inline text={b.text} /></p>;
    case "quote":
      return <blockquote className="m-0 flex flex-col gap-2 border-l-2 border-line-strong pl-3 text-muted">{b.children.map((c, n) => <Block key={n} b={c} doc={doc} />)}</blockquote>;
    case "table":
      return (
        <div className="max-w-full overflow-x-auto rounded-md border border-line" role="region" aria-label="Table" tabIndex={0}>
          {/* w-max: columns keep their natural width (up to 22rem each) and the table scrolls, rather than squeezing every cell to a sliver on a phone. */}
          <table className="w-max min-w-full border-separate border-spacing-0 text-table">
            <thead>
              <tr>{b.head.map((h, n) => (
                <th key={n} scope="col" className={`whitespace-nowrap [&_code]:bg-transparent border-b border-line bg-subtle px-3 py-1.5 font-medium text-muted ${ALIGN[b.align[n]]}`}><Inline text={h} /></th>
              ))}</tr>
            </thead>
            <tbody>{b.rows.map((r, ri) => (
              <tr key={ri}>{r.map((c, n) => (
                <td key={n} className={`px-3 py-1.5 align-top ${ri < b.rows.length - 1 ? "border-b border-line" : ""} ${ALIGN[b.align[n]]} ${b.align[n] === "right" ? "tabular-nums" : ""}`}><div className="max-w-[22rem] break-words"><Inline text={c} /></div></td>
              ))}</tr>
            ))}</tbody>
          </table>
        </div>
      );
    case "list": {
      const items = b.items.map((it, n) => (
        <li key={n} className="pl-0.5">
          {it.head.length > 0 && <Lines lines={it.head} />}
          {it.children.length > 0 && <div className="mt-1 flex flex-col gap-1.5">{it.children.map((c, ci) => <Block key={ci} b={c} doc={doc} />)}</div>}
        </li>
      ));
      return b.ordered
        ? <ol start={b.start !== 1 ? b.start : undefined} className="m-0 flex list-decimal flex-col gap-1 pl-6 marker:text-faint">{items}</ol>
        : <ul className="m-0 flex list-disc flex-col gap-1 pl-5 marker:text-faint [&_ul]:list-[circle]">{items}</ul>;
    }
    default:
      return <p className="m-0 break-words"><Lines lines={b.lines} /></p>;
  }
}

function Lines({ lines }) {
  return lines.flatMap((l, n) => (n ? [<br key={`b${n}`} />, <Inline key={n} text={l} />] : [<Inline key={n} text={l} />]));
}

export function Markdown({ text, caption, doc = false, agent = "" }) {
  const blocks = parseBlocks(String(text ?? "").replace(/\r\n?/g, "\n").split("\n"));
  return (
    <LinkAgent.Provider value={agent}>
      <div className={caption ? "flex min-w-0 flex-col gap-2 text-caption text-faint" : `flex min-w-0 flex-col ${doc ? "gap-3" : "gap-2.5"} leading-relaxed`}>
        {blocks.map((b, n) => <Block key={n} b={b} doc={doc} />)}
      </div>
    </LinkAgent.Provider>
  );
}
