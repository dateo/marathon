import { useEffect, useId, useRef, useState } from "react";
import { LoaderCircle } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Field, Input } from "@/components/ui/input";
import { BrandIcon, toast } from "@/components/common";
import { BRAND_ICONS } from "@/lib/brandicons";
import { agentNumber } from "@/lib/format";
import { api } from "@/lib/api";

// AgentLookDialog: an admin names an agent and picks its icon (broker
// agentlook.go). An empty name goes back to AGENT_N_LABEL from .env, or the id.
export function AgentLookDialog({ agent, look, open, onClose }) {
  const ref = useRef(null);
  const id = useId();
  const [name, setName] = useState("");
  const [icon, setIcon] = useState("");
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  useEffect(() => {
    const d = ref.current;
    if (open) { setName(look?.from === "set" ? look.name : ""); setIcon(look?.icon || ""); setError(""); }
    if (d && open && !d.open) d.showModal?.();
    if (d && !open && d.open) d.close?.();
  }, [open]); // eslint-disable-line react-hooks/exhaustive-deps
  const save = async (e) => {
    e.preventDefault();
    setSaving(true); setError("");
    try {
      await api("/api/agents/look", { agent, name, icon }, "PUT");
      toast(`${name.trim() || agent}: saved`);
      onClose(true);
    } catch (err) { setError(err.message); } finally { setSaving(false); }
  };
  const choices = [["", "Colour"], ...Object.entries(BRAND_ICONS).map(([k, v]) => [k, v.title])];
  return (
    <dialog ref={ref} aria-labelledby={`${id}-t`} onCancel={(e) => { e.preventDefault(); onClose(); }}
      onClick={(e) => { if (e.target === ref.current) onClose(); }}
      className="m-auto w-[min(440px,calc(100vw-32px))] rounded-lg border border-line bg-surface p-0 text-fg shadow-lg backdrop:bg-[color-mix(in_srgb,var(--nav-bg)_45%,transparent)]">
      {open && (
        <form onSubmit={save} className="flex flex-col gap-4 p-5">
          <h2 id={`${id}-t`} className="m-0 text-section">Name and icon of {agent}</h2>
          <Field label="Name" htmlFor={`${id}-n`} help={look?.from === "env" ? `Empty: ${look.name} (AGENT_N_LABEL in .env)` : `Empty: ${agent}`} error={error}>
            <Input id={`${id}-n`} value={name} maxLength={40} placeholder={look?.from === "env" ? look.name : agent} autoFocus onChange={(e) => setName(e.target.value)} />
          </Field>
          <fieldset className="m-0 flex flex-col gap-1.5 border-0 p-0">
            <legend className="mb-1.5 p-0 text-label">Icon</legend>
            <div className="grid grid-cols-3 gap-2 sm:grid-cols-5">
              {choices.map(([k, title]) => (
                <label key={k || "none"} className={`flex min-h-16 cursor-pointer flex-col items-center justify-center gap-1 rounded-md border text-caption ${icon === k ? "border-brand bg-brand-soft text-brand" : "border-line hover:bg-hover"}`}>
                  <input type="radio" name={`${id}-i`} value={k} checked={icon === k} onChange={() => setIcon(k)} className="sr-only" />
                  {k ? <BrandIcon id={k} className="size-6" /> : <i className="size-4 rounded-[3px]" style={{ background: `var(--chart-${agentNumber(agent)})` }} aria-hidden />}
                  {title}
                </label>
              ))}
            </div>
            <span className="text-caption text-faint">Logos from Simple Icons; they belong to their brands and only say what the agent runs on.</span>
          </fieldset>
          <div className="flex flex-wrap justify-end gap-2">
            <Button type="button" onClick={() => onClose()}>Cancel</Button>
            <Button type="submit" variant="primary" disabled={saving}>{saving && <LoaderCircle className="animate-spin" />}Save</Button>
          </div>
        </form>
      )}
    </dialog>
  );
}
