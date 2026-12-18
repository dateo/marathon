import { useState } from "react";
import { Pencil } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Tip } from "@/components/ui/tooltip";
import { api } from "@/lib/api";

// A session's title that can be renamed in place, as /rename does in its
// terminal: Enter saves, Esc cancels, an empty name goes back to Claude Code's.
export function RenameTitle({ agent, session, title, onDone, className = "" }) {
  const [draft, setDraft] = useState(null); // null: not editing
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const save = async () => {
    setSaving(true); setError("");
    try {
      await api("/api/session/rename", { agent, session, name: draft.trim() });
      setDraft(null); onDone?.();
    } catch (e) { setError(e.message); } finally { setSaving(false); }
  };
  if (draft === null) return (
    <span className={`group inline-flex min-w-0 max-w-full items-center gap-1 ${className}`}>
      <span className="min-w-0 truncate" title={title}>{title}</span>
      <Tip label="Rename session"><Button variant="ghost" size="icon" className="size-7 shrink-0 text-muted" aria-label="Rename session"
        onClick={(e) => { e.preventDefault(); setDraft(title); }}><Pencil className="size-3.5" /></Button></Tip>
    </span>
  );
  return (
    <span className={`flex min-w-0 flex-1 flex-col gap-0.5 ${className}`}>
      <input autoFocus aria-label="Session name" value={draft} disabled={saving} placeholder="Claude Code's own title"
        className="w-full min-w-0 rounded-md border border-line bg-surface px-2 py-1 text-table font-normal text-fg"
        onChange={(e) => setDraft(e.target.value)} onBlur={() => !saving && !error && setDraft(null)}
        onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); save(); } else if (e.key === "Escape") { e.stopPropagation(); setDraft(null); setError(""); } }} />
      {error && <span className="text-caption font-normal text-danger">{error}</span>}
    </span>
  );
}
