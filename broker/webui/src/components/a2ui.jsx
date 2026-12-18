import { createContext, useContext, useMemo, useReducer, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { Field, Input, Textarea } from "@/components/ui/input";
import { RadioGroup, RadioItem, CheckItem } from "@/components/ui/choice";
import { Markdown } from "@/components/markdown";

// Renders an A2UI v1.0 createSurface (Basic Catalog subset the broker emits:
// Card, Column, Row, Text, TextField, ChoicePicker, Tabs, Button). Rows of only
// Buttons become the inspector footer; inside Tabs only the shown tab's.
// All text is rendered as text.

const unescape = (p) => p.replace(/~1/g, "/").replace(/~0/g, "~");
function get(obj, path) {
  let cur = obj;
  for (const part of path.split("/").slice(1)) { if (cur == null) return undefined; cur = cur[unescape(part)]; }
  return cur;
}
function set(obj, path, value) {
  const parts = path.split("/").slice(1).map(unescape);
  let cur = obj;
  parts.slice(0, -1).forEach((p, i) => { if (cur[p] == null) cur[p] = /^\d+$/.test(parts[i + 1]) ? [] : {}; cur = cur[p]; });
  cur[parts[parts.length - 1]] = value;
}
// A data binding is {"@path": "/a/b"} (A2UI v1.0 DataBinding), nothing else.
const isBound = (v) => v && typeof v === "object" && !Array.isArray(v) && "@path" in v;
const pathOf = (v) => v["@path"];
export function resolve(value, model) {
  if (isBound(value)) return get(model, pathOf(value));
  if (value && typeof value === "object" && !Array.isArray(value))
    return Object.fromEntries(Object.entries(value).map(([k, v]) => [k, resolve(v, model)]));
  return value;
}

// Text components are Markdown (markdown.jsx); re-exported for the chat.
export { Markdown };

// children({ body, buttons }) places the surface: body in the inspector,
// buttons (with their resolved context) in its footer.
// onChange(path, value) reports a choice the user made (e.g. to reload a form).
// Ctrl/Cmd+Enter in a long text field presses the primary button: FootButtons
// puts its action in this ref.
const Submit = createContext(null);

// modelRef: gets the data model, for a form that keeps its input when it is replaced.
export function Surface({ id, messages, children, onChange, modelRef, agent }) {
  const create = (messages || []).map((m) => m.createSurface).find(Boolean);
  const model = useRef(null);
  const submit = useRef(null);
  if (model.current === null || model.current.__id !== id) {
    model.current = structuredClone(create?.dataModel || {});
    Object.defineProperty(model.current, "__id", { value: id });
  }
  const [, redraw] = useReducer((x) => x + 1, 0);
  const [shownTab, setShownTab] = useState({}); // Tabs id → index
  const [filter, setFilter] = useState({}); // filterable ChoicePicker id → search
  if (modelRef) modelRef.current = model.current;
  const comps = useMemo(() => new Map((create?.components || []).map((c) => [c.id, c])), [create]);
  if (!create) return null;
  const foot = [];

  const node = (cid) => {
    const c = comps.get(cid);
    if (!c) return null;
    switch (c.component) {
      case "Card": return node(c.child);
      case "Column": return <div key={cid} className="flex flex-col gap-4">{(c.children || []).map(node)}</div>;
      case "Row": {
        const kids = (c.children || []).map((k) => comps.get(k));
        if (kids.length && kids.every((k) => k?.component === "Button")) { foot.push(...kids); return null; }
        return <div key={cid} className="flex flex-wrap items-center gap-2">{(c.children || []).map(node)}</div>;
      }
      case "Text": return <Markdown key={cid} text={c.text} caption={c.variant === "caption"} agent={agent} />;
      case "TextField": {
        const fid = `f-${id}-${cid}`;
        const path = isBound(c.value) ? pathOf(c.value) : null;
        const placeholder = c.placeholder == null ? undefined : String(resolve(c.placeholder, model.current) ?? "");
        const props = { id: fid, name: cid, placeholder, defaultValue: (path && get(model.current, path)) || "",
          onChange: (e) => path && set(model.current, path, e.target.value) };
        const onKeyDown = (e) => {
          if (e.key === "Enter" && (e.ctrlKey || e.metaKey) && !e.nativeEvent.isComposing && submit.current) { e.preventDefault(); submit.current(); }
        };
        const input = c.variant === "longText" ? <Textarea {...props} onKeyDown={onKeyDown} />
          : c.variant === "number" ? <Input {...props} type="text" inputMode="decimal" />
          : <Input {...props} type={c.variant === "obscured" ? "password" : "text"} />;
        return <Field key={cid} label={c.label} htmlFor={fid}>{input}</Field>;
      }
      case "Tabs": {
        const tabs = c.tabs || [];
        const at = Math.min(shownTab[cid] || 0, tabs.length - 1);
        return (
          <div key={cid} className="flex flex-col gap-3">
            <div role="tablist" className="flex gap-1 border-b border-line">
              {tabs.map((t, n) => (
                <button key={n} type="button" role="tab" id={`${id}-${cid}-tab${n}`} aria-selected={n === at} aria-controls={`${id}-${cid}-panel`}
                  onClick={() => setShownTab((s) => ({ ...s, [cid]: n }))}
                  className={`-mb-px border-b-2 px-3 py-2 text-table pointer-coarse:min-h-target-touch ${n === at ? "border-brand font-medium text-brand" : "border-transparent text-muted hover:text-fg"}`}>
                  {String(resolve(t.title, model.current) ?? "")}
                </button>
              ))}
            </div>
            <div role="tabpanel" id={`${id}-${cid}-panel`} aria-labelledby={`${id}-${cid}-tab${at}`}>{tabs[at] && node(tabs[at].child)}</div>
          </div>
        );
      }
      case "ChoicePicker": {
        const path = isBound(c.value) ? pathOf(c.value) : null;
        const current = (path && get(model.current, path)) || [];
        const store = (v) => { if (path) { set(model.current, path, v); redraw(); onChange?.(path, v); } };
        const multi = c.variant === "multipleSelection";
        const ext = c["@metadata"]?.extensions?.marathon || {}; // the broker's typedValues
        // allowCustom (our extension): what is typed in the search is a value too.
        // A value chosen that way shows as an option of its own, so it can be unticked.
        const listed = new Set((c.options || []).map((o) => o.value));
        const typed = ext.allowCustom ? current.filter((v) => v && !listed.has(v)).map((v) => ({ label: v, value: v })) : [];
        const all = [...typed, ...(c.options || [])];
        // Several chosen: in the order the options are listed, as the terminal sends them.
        const toggle = (value, on) => store(on ? [...new Set([...all.map((o) => o.value), value])].filter((v) => v === value || current.includes(v))
          : current.filter((v) => v !== value));
        const label = c.label == null ? "" : String(resolve(c.label, model.current) ?? "");
        const name = label || c["@accessibility"]?.label || undefined;
        // filterable: a search field; the chosen options stay in the list.
        const raw = filter[cid] || "";
        const q = raw.trim().toLowerCase();
        const matches = (t) => (c.options || []).filter((o) => String(o.label).toLowerCase().includes(t));
        const options = all.filter((o) => !q || current.includes(o.value) || String(o.label).toLowerCase().includes(q));
        const add = () => { const v = raw.trim(); if (v) { if (!current.includes(v)) toggle(v, true); setFilter((f) => ({ ...f, [cid]: "" })); } };
        const search = c.filterable && (
          <Input type="search" aria-label={`Search: ${name || "options"}`} placeholder={ext.placeholder || "Search…"} value={raw}
            onChange={(e) => {
              const t = e.target.value;
              setFilter((f) => ({ ...f, [cid]: t }));
              // One choice: a path that is in no option is the value itself; one that
              // is an option picks it; while it still matches some, a typed value goes.
              const v = t.trim();
              if (!ext.allowCustom || multi || !v) return;
              if (listed.has(v)) store([v]);
              else if (matches(v.toLowerCase()).length === 0) store([v]);
              else if (typed.length) store(listed.has("") ? [""] : []);
            }}
            onKeyDown={(e) => { if (ext.allowCustom && multi && e.key === "Enter" && !e.nativeEvent.isComposing) { e.preventDefault(); add(); } }} />
        );
        const fresh = ext.allowCustom && raw.trim() && !listed.has(raw.trim()) && matches(q).length === 0;
        const none = q && options.length === 0 && <p className="m-0 text-caption text-muted">Nothing matches.</p>;
        const custom = fresh && (multi
          ? <div className="flex items-center gap-2"><Button type="button" onClick={add}>Add “{raw.trim()}”</Button><span className="text-caption text-muted">or press Enter</span></div>
          : <p className="m-0 text-caption text-muted">Not in the list: “{raw.trim()}” is used.</p>);
        if (c.displayStyle === "chips") {
          // Options as chips (Basic Catalog displayStyle "chips"): one tap answers.
          // Tapping the chosen chip again: back to the "" option (Default) if there is one.
          const offNone = (c.options || []).some((o) => o.value === "") ? [""] : [];
          return (
            <div key={cid} className="flex flex-col gap-1.5">
              {label && <span className="text-label" id={`${id}-${cid}-label`}>{label}</span>}
              {search}
              <div role={multi ? "group" : "radiogroup"} aria-label={label ? undefined : name} aria-labelledby={label ? `${id}-${cid}-label` : undefined} className="flex flex-wrap gap-2">
                {options.map((o) => {
                  const on = current.includes(o.value);
                  return (
                    <button key={o.value} type="button" role={multi ? "checkbox" : "radio"} aria-checked={on}
                      onClick={() => (multi ? toggle(o.value, !on) : store(on ? offNone : [o.value]))}
                      className={`min-h-9 rounded-md border px-3 py-1.5 text-left text-table transition-colors duration-in pointer-coarse:min-h-target-touch ${on ? "border-brand bg-brand-soft font-medium text-brand" : "border-line-strong bg-surface text-fg hover:bg-hover"}`}>
                      {o.label}
                    </button>
                  );
                })}
              </div>
              {custom || none}
            </div>
          );
        }
        return (
          <fieldset key={cid} className="m-0 flex min-w-0 flex-col gap-1.5 border-0 p-0">
            <legend className="mb-1.5 p-0 text-label">{label}</legend>
            {search}
            <div className={c.filterable ? "flex max-h-64 flex-col gap-1.5 overflow-y-auto" : "contents"}>
              {c.variant === "multipleSelection"
                ? options.map((o, n) => (
                  <CheckItem key={o.value} id={`${id}-${cid}-${n}`} label={o.label} checked={current.includes(o.value)}
                    onCheckedChange={(on) => toggle(o.value, on)} />))
                : <RadioGroup value={current[0] || ""} onValueChange={(v) => store([v])} aria-label={name}>
                    {options.map((o) => <RadioItem key={o.value} id={`${id}-${cid}-${o.value}`} value={o.value} label={o.label} />)}
                  </RadioGroup>}
            </div>
            {custom || none}
          </fieldset>
        );
      }
      default: return null;
    }
  };

  const body = node("root");
  // Primary action first, as the inspector footer lays it out.
  const buttons = foot.sort((a, b) => (b.variant === "primary") - (a.variant === "primary"));
  const label = (b) => comps.get(b.child)?.text ?? b.id;
  return <Submit.Provider value={submit}>{children({
    body: <div className="flex flex-col gap-4">{body}</div>,
    buttons: buttons.map((b) => ({
      id: b.id, label: label(b), primary: b.variant === "primary", borderless: b.variant === "borderless", event: b.action?.event,
      context: () => resolve(b.action?.event?.context || {}, model.current),
    })),
  })}</Submit.Provider>;
}

export function FootButtons({ buttons, busy, onAct, busyLabel = "Sending…" }) {
  const submit = useContext(Submit);
  const primary = buttons.find((b) => b.primary);
  if (submit) submit.current = primary && !busy ? () => onAct(primary) : null;
  return buttons.map((b) => (
    <Button key={b.id} variant={b.primary ? "primary" : b.borderless ? "ghost" : "default"} disabled={!!busy} onClick={() => onAct(b)}>
      {busy === b.id ? busyLabel : b.label}
    </Button>
  ));
}
