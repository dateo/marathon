import { useCallback, useEffect, useRef, useState } from "react";
import { CircleCheck, FileUp, KeyRound, LoaderCircle, Power, TriangleAlert } from "lucide-react";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/dialog";
import { Field, Input } from "@/components/ui/input";
import { CheckItem } from "@/components/ui/choice";
import { ErrorLine, Why, toast } from "@/components/common";
import { api, SignedOut, sleep } from "@/lib/api";
import { PhoneCard } from "@/pages/Settings";

// Sign-in settings: the phone sign-in code (Settings.jsx), then OIDC. The provider is imported from its issuer, its
// Well-Known URL or a saved openid-configuration file: the broker reads and
// checks the document, and only the issuer is kept. Client ID and secret are
// typed in. Saving goes through the host worker, which writes the BROKER_OIDC_*
// keys into .env and recreates the broker (broker/oidcadmin.go). The secret is
// write-only: the page only learns whether one is set.

const empty = { issuer: "", clientId: "", clientSecret: "", hasSecret: false, redirectUrl: "", allowRoles: "", allowGroups: "", allowEmails: "", adminRoles: "", adminGroups: "", adminEmails: "", only: false, sessionHours: 12 };

function Endpoint({ label, value }) {
  if (!value) return null;
  return (
    <div className="grid grid-cols-[6.5rem_1fr] gap-2 text-table">
      <span className="text-muted">{label}</span>
      <span className="min-w-0 break-all text-data" translate="no">{value}</span>
    </div>
  );
}

// waitForBroker polls until the recreated broker answers again.
async function waitForBroker() {
  for (let i = 0; i < 40; i++) {
    await sleep(1500);
    try {
      const r = await fetch("/healthz", { cache: "no-store" });
      if (r.ok) return true;
    } catch { /* still restarting */ }
  }
  return false;
}

export function SignInSettingsPage({ onSignedOut }) {
  const [data, setData] = useState(null);
  const [form, setForm] = useState(empty);
  const [source, setSource] = useState("");
  const [info, setInfo] = useState(null); // the last import
  const [importing, setImporting] = useState(false);
  const [saving, setSaving] = useState("");
  const [failure, setFailure] = useState("");
  const [askOff, setAskOff] = useState(false);
  const file = useRef(null);

  const fail = useCallback((e) => { if (e instanceof SignedOut) onSignedOut(); else setFailure(e.message || "no answer"); }, [onSignedOut]);

  useEffect(() => {
    api("/api/oidc/settings").then((d) => {
      setData(d);
      setForm({ ...empty, ...d.settings, clientSecret: "", redirectUrl: d.settings.redirectUrl || d.suggestedRedirect });
      setSource(d.settings.issuer || "");
    }).catch(fail);
  }, [fail]);

  const set = (k) => (e) => setForm((f) => ({ ...f, [k]: e?.target ? e.target.value : e }));

  const runImport = async (src) => {
    setImporting(true); setFailure(""); setInfo(null);
    try {
      const d = await api("/api/oidc/discover", { source: src });
      setInfo(d);
      setForm((f) => ({ ...f, issuer: d.issuer }));
      if (!src.trim().startsWith("{")) setSource(d.issuer);
    } catch (e) { fail(e); } finally { setImporting(false); }
  };

  const fromFile = async (e) => {
    const f = e.target.files?.[0];
    e.target.value = "";
    if (!f) return;
    if (f.size > 1 << 20) { setFailure("The file is larger than an OpenID configuration."); return; }
    const text = await f.text();
    setSource(text.trim());
    runImport(text);
  };

  const save = async (body, what) => {
    setSaving(what); setFailure("");
    try {
      const j = await api("/api/oidc/save", body);
      let job = null;
      for (let i = 0; i < 60; i++) {
        await sleep(700);
        try { job = (await api(`/api/containers/job?id=${j.id}`)).job; } catch (e) {
          if (e instanceof SignedOut) throw e;
          break; // the broker is already restarting
        }
        if (job.state === "failed") throw new Error(job.error || "The host worker could not save the settings.");
        if (job.state === "done") break;
      }
      toast("Saved to .env. The broker restarts with the new settings…");
      if (await waitForBroker()) location.reload();
      else setFailure("The broker did not come back within a minute. Check the Containers page or `docker compose logs session-broker`.");
    } catch (e) { fail(e); setSaving(""); }
  };

  const submit = (e) => {
    e.preventDefault();
    if (!info && form.issuer !== data?.settings.issuer) { setFailure("Import the provider first."); return; }
    if (!form.issuer) { setFailure("Import the provider first."); return; }
    save({ ...form, issuer: form.issuer, sessionHours: Number(form.sessionHours) || 12 }, "save");
  };

  const s = data?.settings;
  const worker = data?.hostWorker && !data?.workerOutdated;
  const busy = !!saving;
  const workerWhy = !data ? "" : !data.hostWorker ? "No host worker is connected." : data.workerOutdated ? "The host worker is too old: rebuild and restart stackctl." : "";
  const noList = !`${form.allowRoles}${form.allowGroups}${form.allowEmails}`.trim();

  return (
    <main id="main" className="mx-auto flex w-full max-w-[960px] flex-col gap-4 p-3 sm:p-6">
      <header className="flex flex-wrap items-end gap-x-6 gap-y-3">
        <div className="min-w-[min(100%,22rem)] flex-1">
          <h1 className="m-0 text-page-title">Sign-in</h1>
          <p className="m-0 text-table text-muted">
            {!data ? "Asking the broker…" : data.active
              ? <>Signing in through <span className="text-data" translate="no">{s.issuer}</span>{s.only ? ", SSO only." : ", and with the inbox token."}</>
              : "Only the inbox token signs in. Import an OpenID provider such as Keycloak to sign in with SSO."}
          </p>
        </div>
        {data && <Badge tone={data.active ? "success" : "neutral"}>{data.active ? "OIDC on" : "OIDC off"}</Badge>}
      </header>

      {/* Signing in a phone belongs here too: the same card as on Settings. */}
      <PhoneCard onSignedOut={onSignedOut} />

      {failure && <ErrorLine>{failure}</ErrorLine>}
      {data?.workerOutdated && <ErrorLine>The host worker (stackctl on the host) is older than the broker and cannot save these settings. Rebuild it with <code className="text-data">make tui-build</code>, then restart it: <code className="text-data">systemctl --user restart stackctl-serve</code>, or quit and start stackctl again.</ErrorLine>}
      {data && !data.hostWorker && <ErrorLine>No host worker is connected, so the settings cannot be saved from here. Keep stackctl open on the host, or run <code className="text-data">make serve-install</code>.</ErrorLine>}

      <form onSubmit={submit} className="flex flex-col gap-4" noValidate>
        <Card className="min-w-0">
          <CardHeader><CardTitle>Provider</CardTitle><span className="text-caption text-faint">Imported from its discovery document</span></CardHeader>
          <div className="flex flex-col gap-3 px-4 pb-4">
            <Field label="Issuer, Well-Known URL or openid-configuration" htmlFor="oidc-source"
              help="Keycloak: Realm settings › General › Endpoints › OpenID Endpoint Configuration. The broker fetches it, so the provider must be reachable from the stack.">
              <div className="flex flex-wrap gap-2">
                <Input id="oidc-source" className="min-w-0 flex-1 basis-64" value={source} spellCheck={false} translate="no"
                  placeholder="https://keycloak.example/realms/marathon/.well-known/openid-configuration"
                  onChange={(e) => { setSource(e.target.value); setInfo(null); }}
                  onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); runImport(source); } }} />
                <Button type="button" onClick={() => runImport(source)} disabled={importing || !source.trim()}>
                  {importing ? <LoaderCircle className="animate-spin" /> : <CircleCheck />}Import
                </Button>
                <Button type="button" variant="ghost" onClick={() => file.current?.click()} title="Import a saved openid-configuration file"><FileUp />File…</Button>
                <input ref={file} type="file" accept=".json,application/json" hidden onChange={fromFile} />
              </div>
            </Field>
            {info && (
              <div className="flex flex-col gap-1.5 rounded-md border border-line bg-subtle px-3 py-2.5">
                <Endpoint label="Issuer" value={info.issuer} />
                <Endpoint label="Login" value={info.authorization_endpoint} />
                <Endpoint label="Token" value={info.token_endpoint} />
                <Endpoint label="Keys" value={info.jwks_uri} />
                <Endpoint label="Logout" value={info.end_session_endpoint} />
                {(info.warnings || []).map((w) => (
                  <p key={w} className="m-0 flex items-start gap-1.5 text-caption text-warning"><TriangleAlert className="mt-px size-3.5 shrink-0" aria-hidden />{w}</p>
                ))}
                <p className="m-0 text-caption text-faint">Only the issuer is saved. The broker reads the endpoints from the provider when it starts; the rest of the document is discarded. Client ID and secret are not in it: enter them below.</p>
              </div>
            )}
          </div>
        </Card>

        <Card className="min-w-0">
          <CardHeader><CardTitle>Client</CardTitle><span className="text-caption text-faint">From the provider's client settings</span></CardHeader>
          <div className="grid gap-3 px-4 pb-4 sm:grid-cols-2">
            <Field label="Client ID" htmlFor="oidc-client"><Input id="oidc-client" value={form.clientId} onChange={set("clientId")} spellCheck={false} translate="no" /></Field>
            <Field label="Client secret" htmlFor="oidc-secret" help={form.hasSecret ? "A secret is set. Leave empty to keep it." : "Keycloak: the client's Credentials tab. Stored in .env only."}>
              <Input id="oidc-secret" type="password" autoComplete="new-password" value={form.clientSecret} onChange={set("clientSecret")}
                placeholder={form.hasSecret ? "•••••••• (unchanged)" : ""} />
            </Field>
            <div className="sm:col-span-2">
              <Field label="Redirect URL" htmlFor="oidc-redirect" help="Register exactly this URL at the client (Valid redirect URIs). It must be the address this page is opened at.">
                <Input id="oidc-redirect" value={form.redirectUrl} onChange={set("redirectUrl")} spellCheck={false} translate="no" />
              </Field>
            </div>
          </div>
        </Card>

        <Card className="min-w-0">
          <CardHeader><CardTitle>Who may sign in</CardTitle><span className="text-caption text-faint">Any one match is enough</span></CardHeader>
          <div className="grid gap-3 px-4 pb-4 sm:grid-cols-3">
            <Field label="Roles" htmlFor="oidc-roles" help="Client roles; realm:<name> for realm roles.">
              <Input id="oidc-roles" value={form.allowRoles} onChange={set("allowRoles")} placeholder="inbox-user" spellCheck={false} />
            </Field>
            <Field label="Groups" htmlFor="oidc-groups" help="From the groups claim.">
              <Input id="oidc-groups" value={form.allowGroups} onChange={set("allowGroups")} spellCheck={false} />
            </Field>
            <Field label="E-mail addresses" htmlFor="oidc-emails" help="Verified addresses only.">
              <Input id="oidc-emails" value={form.allowEmails} onChange={set("allowEmails")} spellCheck={false} />
            </Field>
            <Field label="Session (hours)" htmlFor="oidc-hours">
              <Input id="oidc-hours" type="number" min={1} max={720} value={form.sessionHours} onChange={set("sessionHours")} />
            </Field>
            <div className="flex items-end sm:col-span-2">
              <CheckItem id="oidc-only" checked={form.only} onCheckedChange={(x) => setForm((f) => ({ ...f, only: !!x }))}
                label="SSO only: the browser no longer accepts the inbox token (stackctl keeps it)" />
            </div>
            {noList && form.issuer && <div className="sm:col-span-3"><ErrorLine>Allow at least one role, group or e-mail address; nobody else may sign in.</ErrorLine></div>}
          </div>
        </Card>

        <Card className="min-w-0">
          <CardHeader><CardTitle>Admins</CardTitle><span className="text-caption text-faint">Of those who may sign in; they edit .env and see the phone code</span></CardHeader>
          <div className="grid gap-3 px-4 pb-4 sm:grid-cols-3">
            <Field label="Admin roles" htmlFor="oidc-admin-roles" help="Client roles; realm:<name> for realm roles.">
              <Input id="oidc-admin-roles" value={form.adminRoles} onChange={set("adminRoles")} placeholder="stack-admin" spellCheck={false} />
            </Field>
            <Field label="Admin groups" htmlFor="oidc-admin-groups" help="From the groups claim.">
              <Input id="oidc-admin-groups" value={form.adminGroups} onChange={set("adminGroups")} spellCheck={false} />
            </Field>
            <Field label="Admin e-mail addresses" htmlFor="oidc-admin-emails" help="Verified addresses only.">
              <Input id="oidc-admin-emails" value={form.adminEmails} onChange={set("adminEmails")} spellCheck={false} />
            </Field>
            <p className="m-0 text-caption text-faint sm:col-span-3">Whoever signs in with the inbox token is always an admin. Empty: no SSO user is one.</p>
          </div>
        </Card>

        <div className="flex flex-wrap items-center gap-2">
          <Button type="submit" variant="primary" disabled={busy || !worker || noList || !form.issuer || !form.clientId} aria-describedby={workerWhy ? "signin-why" : undefined}>
            {saving === "save" ? <LoaderCircle className="animate-spin" /> : <KeyRound />}Save and restart the broker
          </Button>
          {data?.active && (
            <Button type="button" variant="danger" disabled={busy || !worker} onClick={() => setAskOff(true)}>
              {saving === "off" ? <LoaderCircle className="animate-spin" /> : <Power />}Switch OIDC off
            </Button>
          )}
          <span className="text-caption text-faint">The broker restarts; open pages reconnect within seconds. Changing who may sign in ends existing SSO sessions.</span>
          {workerWhy && <Why id="signin-why" className="basis-full">Saving is off. {workerWhy}</Why>}
        </div>
      </form>

      <ConfirmDialog open={askOff} tone="danger" title="Switch OIDC sign-in off?" action="Switch off"
        onCancel={() => setAskOff(false)} onConfirm={() => { setAskOff(false); save({ disable: true }, "off"); }}>
        Everyone signed in with SSO is signed out. The inbox token (stackctl, QR code) signs in again; client ID and secret stay in .env.
      </ConfirmDialog>
    </main>
  );
}
