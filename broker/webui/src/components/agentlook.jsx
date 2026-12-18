import { useEffect, useId, useState } from "react";
import { LoaderCircle } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogFooter, DialogTitle } from "@/components/ui/dialog";
import { Field, Input } from "@/components/ui/input";
import { BrandIcon, toast } from "@/components/common";
import { BRAND_ICONS } from "@/lib/brandicons";
import { agentNumber } from "@/lib/format";
import { api } from "@/lib/api";

// AgentLookDialog: an admin names an agent and picks its icon (broker
// agentlook.go). An empty name goes back to AGENT_N_LABEL from .env, or the id.
export function AgentLookDialog({ agent, look, open, onClose }) {
  const id = useId();
  const [name, setName] = useState("");
  const [icon, setIcon] = useState("");
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  useEffect(() => {
    if (open) { setName(look?.from === "set" ? look.name : ""); setIcon(look?.icon || ""); setError(""); }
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
    <Dialog open={open} onClose={() => onClose()} aria-labelledby={`${id}-t`} className="w-[min(500px,calc(100vw-2rem))]">
        <form onSubmit={save} className="flex flex-col gap-4 p-5">
          <DialogTitle id={`${id}-t`}>Name and icon of {agent}</DialogTitle>
          <Field label="Name" htmlFor={`${id}-n`} help={look?.from === "env" ? `Empty: ${look.name} (AGENT_N_LABEL in .env)` : `Empty: ${agent}`} error={error}>
            <Input id={`${id}-n`} value={name} maxLength={40} placeholder={look?.from === "env" ? look.name : agent} autoFocus onChange={(e) => setName(e.target.value)} />
          </Field>
          <fieldset className="m-0 flex flex-col gap-1.5 border-0 p-0">
            <legend className="mb-1.5 p-0 text-label">Icon</legend>
            <div className="grid grid-cols-3 gap-2 sm:grid-cols-6">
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
          <DialogFooter className="mt-0">
            <Button type="button" onClick={() => onClose()}>Cancel</Button>
            <Button type="submit" variant="primary" disabled={saving}>{saving && <LoaderCircle className="animate-spin" />}Save</Button>
          </DialogFooter>
        </form>
    </Dialog>
  );
}
