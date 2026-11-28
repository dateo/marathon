import { useCallback, useEffect, useState } from "react";
import { Cpu } from "lucide-react";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { ErrorLine } from "@/components/common";
import { api, SignedOut } from "@/lib/api";

// The local agents' model (claude-local-N): what our vLLM serves, which one the
// broker's /llm gateway uses, and the choice. A change applies to the next request.

export function ModelsSection({ onSignedOut }) {
  const [data, setData] = useState(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");

  const load = useCallback(async () => {
    try { setData(await api("/api/llm/models")); setError(""); }
    catch (e) { if (e instanceof SignedOut) onSignedOut(); else setError(e.message); }
  }, [onSignedOut]);
  useEffect(() => { load(); }, [load]);

  const choose = async (model) => {
    setBusy(model); setError("");
    try { await api("/api/llm/model", { model }, "PUT"); await load(); }
    catch (e) { if (e instanceof SignedOut) onSignedOut(); else setError(e.message); }
    finally { setBusy(""); }
  };

  return (
    <Card className="min-w-0">
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Cpu className="size-4" aria-hidden />Local model</CardTitle>
        <span className="text-caption text-faint">The model of the local agents (claude-local-N), served by our vLLM through the broker.</span>
      </CardHeader>
      <div className="flex flex-col gap-2 p-4 pt-0">
        {data && !data.configured && <p className="m-0 text-table text-muted">No local model server configured (VLLM_URL, VLLM_API_KEY in .env).</p>}
        {data?.stale && <ErrorLine>The chosen model is no longer served; local agents use {data.model} until you choose.</ErrorLine>}
        {data?.error && <ErrorLine>The model server did not answer: {data.error}</ErrorLine>}
        {error && <ErrorLine>{error}</ErrorLine>}
        {data?.configured && (data.models || []).length > 0 && (
          <fieldset className="m-0 flex flex-col gap-1.5 border-0 p-0" disabled={!!busy}>
            <legend className="sr-only">Model of the local agents</legend>
            {data.models.map((m) => (
              <label key={m.id} className="flex flex-wrap items-center gap-2 text-body">
                <input type="radio" name="llm-model" value={m.id} checked={!data.stale && data.model === m.id}
                  onChange={() => choose(m.id)} aria-label={m.id} />
                <span translate="no">{m.id}</span>
                {m.maxModelLen > 0 && <span className="text-caption text-muted">{m.maxModelLen.toLocaleString("en-US")} tokens</span>}
                {data.model === m.id && !data.stale && <Badge tone="success">in use</Badge>}
              </label>
            ))}
          </fieldset>
        )}
      </div>
    </Card>
  );
}
