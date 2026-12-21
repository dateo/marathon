import { useCallback, useEffect, useMemo, useState } from "react";
import { Bell, BellOff, BellRing, ChevronRight, Copy, Eye, EyeOff, LoaderCircle, Play, Save, Search, Trash2, TriangleAlert, Undo2 } from "lucide-react";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Tip } from "@/components/ui/tooltip";
import { Input, Select } from "@/components/ui/input";
import { Switch } from "@/components/ui/choice";
import { ConfirmDialog } from "@/components/ui/dialog";
import { DataTable } from "@/components/ui/table";
import { ErrorLine, toast } from "@/components/common";
import { api, SignedOut, sleep } from "@/lib/api";
import { copyText } from "@/lib/clipboard";
import { groupRows, managedElsewhere } from "@/lib/envgroups";
import { absFmt, rel } from "@/lib/format";
import { disablePush, enablePush, pushState, testPush } from "@/lib/webpush";

// Settings: notifications on this device, for everyone signed in; for admins
// (broker/admin.go) also the phone sign-in codes (SSO, and the
// token link as stackctl's Inbox tab, w) and the stack's .env (as stackctl's Env tab). The broker cannot
// read .env: the host worker reports it, secrets only as set or not set, and
// writes a change (broker/envadmin.go). A saved .env reaches the containers when
// the configuration is applied.

export function AdminOnly() {
  return (
    <main id="main" className="w-full max-w-[960px] p-3 sm:p-6">
      <ErrorLine>This page is for admins. Sign in with the inbox token, or ask an admin to add you to BROKER_OIDC_ADMIN_EMAILS, BROKER_OIDC_ADMIN_GROUPS or BROKER_OIDC_ADMIN_ROLES.</ErrorLine>
    </main>
  );
}

// phoneCodes: the codes the card offers. SSO: the address alone, the phone
// opens the web UI and signs in there. Token: the sign-in link, which signs the
// phone in at once (and which the iOS app reads).
export function phoneCodes(d) {
  const out = [];
  if (d?.addressQr && (d.sso || d.oidcOnly)) out.push({ id: "sso", label: "SSO sign-in", qr: d.addressQr, url: d.address,
    note: "Opens the web UI on the phone; sign in there with SSO. The code holds no secret." });
  if (d?.qr) out.push({ id: "token", label: "Token sign-in", qr: d.qr, url: d.link,
    note: "Signs the phone in at once. The code holds the inbox token: anyone who sees it can approve commands in your agents." });
  if (d?.addressQr && !d.sso && !d.oidcOnly) out.push({ id: "address", label: "Address only", qr: d.addressQr, url: d.address,
    note: "Opens the web UI on the phone; no secret, so the phone still has to sign in." });
  return out;
}

export function PhoneCard({ onSignedOut }) {
  const [d, setD] = useState(null);
  const [failure, setFailure] = useState("");
  const [pick, setPick] = useState("");
  const [shown, setShown] = useState(false);
  const [copyFailed, setCopyFailed] = useState(false);

  useEffect(() => {
    api("/api/phone").then(setD).catch((e) => { if (e instanceof SignedOut) onSignedOut(); else setFailure(e.message); });
  }, [onSignedOut]);

  const codes = phoneCodes(d);
  const code = codes.find((c) => c.id === pick) || codes[0];

  const copy = async () => {
    const ok = await copyText(code.url);
    setCopyFailed(!ok);
    if (ok) toast(code.id === "token"
      ? "Sign-in link copied. It contains the inbox token: share it only with your own devices." : "Address copied.");
  };

  return (
    <Card className="min-w-0">
      <CardHeader><CardTitle>Connect a phone</CardTitle><span className="text-caption text-faint">Scan with the camera or the marathon app</span></CardHeader>
      <div className="flex flex-col gap-3 px-4 pb-4">
        {failure && <ErrorLine>{failure}</ErrorLine>}
        {!d && !failure && <p className="m-0 text-table text-muted">Asking the broker…</p>}
        {d && (
          <>
            <div className="grid grid-cols-[7rem_1fr] gap-x-3 gap-y-1 text-table">
              <span className="text-muted">Address</span><span className="break-all text-data" translate="no">{d.address}</span>
              <span className="text-muted">Allowed</span><span>{d.loopback ? "this machine only" : d.allow ? `this machine and ${d.allow}` : "anyone who reaches the address"}</span>
            </div>
            {d.loopback && (
              <p className="m-0 flex items-start gap-1.5 text-table text-warning"><TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden />
                Only this machine can open this address. To use a phone, publish the web UI on a VPN interface or your LAN (BROKER_BIND below, or stackctl: Inbox tab, w, b).</p>
            )}
            {d.oidcOnly && <p className="m-0 text-caption text-faint">SSO only (BROKER_OIDC_ONLY): the inbox token no longer signs in a browser, so there is no token code.</p>}
            {codes.length > 1 && (
              <div className="flex flex-wrap gap-2" role="radiogroup" aria-label="Which code">
                {codes.map((c) => (
                  <Button key={c.id} type="button" role="radio" aria-checked={c.id === code.id}
                    variant={c.id === code.id ? "primary" : "ghost"} onClick={() => setPick(c.id)}>{c.label}</Button>
                ))}
              </div>
            )}
            {code && (
              <>
                <p className="m-0 text-caption text-faint">{code.note}</p>
                {shown && (
                  <img className="size-64 max-w-full rounded-md border border-line bg-qr-ground" alt={`QR code: ${code.label}`}
                    src={`data:image/svg+xml;charset=utf-8,${encodeURIComponent(code.qr)}`} />
                )}
                <div className="flex flex-wrap gap-2">
                  <Button type="button" variant={shown ? "ghost" : "primary"} onClick={() => setShown((x) => !x)}>
                    {shown ? <EyeOff /> : <Eye />}{shown ? "Hide the code" : "Show the QR code"}
                  </Button>
                  <Button type="button" variant="ghost" onClick={copy}><Copy />{code.id === "token" ? "Copy sign-in link" : "Copy address"}</Button>
                  {copyFailed && <ErrorLine>This browser did not allow copying. Select the address above and copy it by hand.</ErrorLine>}
                </div>
              </>
            )}
          </>
        )}
      </div>
    </Card>
  );
}

// saveEnv writes values into .env through the host worker (operation
// env_save) and waits until it has.
export async function saveEnv(set) {
  const j = await api("/api/env/save", { set });
  for (let i = 0; ; i++) {
    await sleep(700);
    const { job } = await api(`/api/containers/job?id=${encodeURIComponent(j.id)}`);
    if (job.state === "failed") throw new Error(job.error || "The host worker could not save .env.");
    if (job.state === "done") return;
    if (i > 40) throw new Error("The host worker did not answer; see Containers, Recent operations.");
  }
}

// rowStatus: what the Env tab shows in its Status column.
export function rowStatus(row) {
  if (row.missing) return { tone: "warning", text: row.default ? `Missing (default ${row.default})` : "Missing" };
  if (row.problem) return { tone: "danger", text: row.problem.charAt(0).toUpperCase() + row.problem.slice(1) };
  if (row.secret && !row.set) return { tone: "neutral", text: "Not set" };
  return { tone: "success", text: "OK" };
}

// changes keeps what differs from the report: a secret only when typed, never
// a locked key (one only stackctl may change: broker/envadmin.go, webEditable).
export function changes(rows, edits) {
  const out = {};
  for (const r of rows) {
    if (!(r.key in edits) || r.locked) continue;
    const v = edits[r.key].trim();
    if (r.secret ? v !== "" : r.missing || v !== (r.value || "")) out[r.key] = v;
  }
  return out;
}

// EnvField: the field for one key, as the host worker describes it
// (tui/envinput.go): a switch for on/off keys, a drop-down for keys with a
// fixed set of values, a number field with its range, a URL field; else text,
// and a write-only password field for secrets. value "" on a key missing from
// .env shows its default.
export function EnvField({ row, id, value, invalid, onChange }) {
  const input = row.input;
  const shown = value === "" && row.missing ? row.default || "" : value;
  if (input?.type === "switch" && input.choices?.length === 2) {
    const [off, on] = input.choices.map((c) => c.value);
    const known = shown === off || shown === on || shown === "";
    if (known) {
      const checked = shown === on;
      return (
        <span className="flex h-8 items-center gap-2 pointer-coarse:min-h-target-touch">
          <Switch id={id} checked={checked} onCheckedChange={(c) => onChange(c ? on : off)} aria-invalid={invalid || undefined} />
          <span className="text-data" translate="no">{checked ? on : off}</span>
        </span>
      );
    }
  }
  if ((input?.type === "choice" || input?.type === "switch") && input.choices?.length) {
    const listed = input.choices.some((c) => c.value === shown);
    return (
      <Select id={id} className="min-w-0 flex-1 text-data" translate="no" value={shown} invalid={invalid}
        onChange={(e) => onChange(e.target.value)}>
        {!listed && <option value={shown}>{shown === "" ? "(empty)" : `${shown} (not one of the choices)`}</option>}
        {input.choices.map((c) => <option key={c.value} value={c.value}>{c.label && c.label !== c.value ? `${c.value} · ${c.label}` : c.value}</option>)}
      </Select>
    );
  }
  const number = input?.type === "number";
  return (
    <Input id={id} className={`min-w-0 flex-1 text-data ${number ? "max-w-40" : ""}`} spellCheck={false} translate="no"
      type={row.secret ? "password" : number ? "number" : input?.type === "url" ? "url" : "text"}
      inputMode={number ? "numeric" : undefined} min={number ? input.min : undefined} max={number ? input.max : undefined} step={number ? 1 : undefined}
      autoComplete={row.secret ? "new-password" : "off"}
      value={value} invalid={invalid}
      placeholder={row.secret ? (row.set ? "•••••••• (set; leave empty to keep it)" : "not set") : row.missing ? row.default || "" : input?.type === "url" ? "https://…" : ""}
      onChange={(e) => onChange(e.target.value)} />
  );
}

export function EnvCard({ onSignedOut }) {
  const [d, setD] = useState(null);
  const [failure, setFailure] = useState("");
  const [edits, setEdits] = useState({});
  const [filter, setFilter] = useState("");
  const [busy, setBusy] = useState("");
  const [saved, setSaved] = useState(false);

  const fail = useCallback((e) => { if (e instanceof SignedOut) onSignedOut(); else setFailure(e.message || "no answer"); }, [onSignedOut]);
  const load = useCallback(() => api("/api/env").then(setD).catch(fail), [fail]);
  useEffect(() => { load(); }, [load]);

  const [all, setAll] = useState(false); // also the keys the stack sets itself
  const [open, setOpen] = useState({}); // group id -> open
  const rows = useMemo(() => d?.env?.rows || [], [d]);
  const q = filter.trim().toLowerCase();
  const tucked = useCallback((r) => !r.problem && !!managedElsewhere(r.key, rows), [rows]);
  const hidden = useMemo(() => rows.filter(tucked).length, [rows, tucked]);
  const shown = useMemo(() => rows.filter((r) => (all || q || !tucked(r))
    && (!q || `${r.key} ${r.description || ""}`.toLowerCase().includes(q))), [rows, q, all, tucked]);
  const groups = useMemo(() => groupRows(shown), [shown]);
  const diff = changes(rows, edits);
  const n = Object.keys(diff).length;
  const worker = d?.hostWorker && !d?.workerOutdated;

  const save = async () => {
    setBusy("save"); setFailure("");
    try {
      await saveEnv(diff);
      toast(`Saved ${n === 1 ? "1 value" : `${n} values`} to .env.`);
      setEdits({}); setSaved(true);
      await sleep(1500); // the worker reports the new file
      await load();
    } catch (e) { fail(e); } finally { setBusy(""); }
  };

  const apply = async () => {
    setBusy("apply"); setFailure("");
    try {
      const j = await api("/api/containers/action", { action: "apply" });
      location.hash = `#/containers/job/${j.id}`;
    } catch (e) { fail(e); setBusy(""); }
  };

  return (
    <Card className="min-w-0">
      <CardHeader><CardTitle>Environment (.env)</CardTitle><span className="text-caption text-faint">As stackctl's Env tab; secrets are write-only</span></CardHeader>
      <div className="flex flex-col gap-3 px-4 pb-4">
        {failure && <ErrorLine>{failure}</ErrorLine>}
        {d?.workerOutdated && <ErrorLine>The host worker (stackctl on the host) is older than the broker and cannot save .env. Rebuild it with <code className="text-data">make tui-build</code>, then restart it.</ErrorLine>}
        {d && !d.hostWorker && <ErrorLine>No host worker is connected, so .env can be neither read nor saved. Keep stackctl open on the host, or run <code className="text-data">make serve-install</code>.</ErrorLine>}
        {d?.env?.error && <ErrorLine>{d.env.error.charAt(0).toUpperCase() + d.env.error.slice(1)}.</ErrorLine>}
        {!d && !failure && <p className="m-0 text-table text-muted">Asking the broker…</p>}
        {rows.length > 0 && (
          <>
            <div className="relative">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-faint" aria-hidden />
              <Input className="pl-8" value={filter} onChange={(e) => setFilter(e.target.value)} placeholder="Filter keys and descriptions" aria-label="Filter .env" />
            </div>
            <div className="flex flex-col divide-y divide-line rounded-md border border-line">
              {groups.map((g) => {
                const changedHere = g.rows.filter((r) => r.key in diff).length;
                const isOpen = !!q || (open[g.id] ?? g.problems > 0);
                return (
                  <section key={g.id} aria-labelledby={`envg-${g.id}`}>
                    <button type="button" id={`envg-${g.id}`} aria-expanded={isOpen} onClick={() => setOpen((o) => ({ ...o, [g.id]: !isOpen }))}
                      className="flex w-full items-center gap-2 px-3 py-2.5 text-left hover:bg-hover pointer-coarse:min-h-row-h-touch">
                      <ChevronRight className={`size-4 shrink-0 text-faint transition-transform ${isOpen ? "rotate-90" : ""}`} aria-hidden />
                      <span className="flex min-w-0 flex-1 flex-col">
                        <span className="text-label font-semibold">{g.title}</span>
                        {g.hint && <span className="truncate text-caption text-faint">{g.hint}</span>}
                      </span>
                      {changedHere > 0 && <Badge tone="info">{changedHere} changed</Badge>}
                      {g.problems > 0 && <Badge tone="warning">{g.problems} to check</Badge>}
                      <span className="text-caption tabular-nums text-faint">{g.rows.length}</span>
                    </button>
                    {isOpen && (
                      <ul className="m-0 flex list-none flex-col divide-y divide-line border-t border-line px-3 p-0">
                        {g.rows.map((r) => {
                          const st = rowStatus(r);
                          const id = `env-${r.key}`;
                          const value = r.key in edits ? edits[r.key] : r.secret ? "" : r.value || "";
                          const changed = r.key in diff;
                          const elsewhere = managedElsewhere(r.key, rows);
                          return (
                            <li key={r.key} className="flex flex-col gap-1 px-3 py-2.5" data-key={r.key}>
                              <div className="flex flex-wrap items-center gap-2">
                                <label htmlFor={id} className="text-data font-semibold" translate="no">{r.key}</label>
                                <Badge tone={changed ? "info" : st.tone}>{changed ? "Changed" : st.text}</Badge>
                                {elsewhere && <span className="text-caption text-faint">{elsewhere}</span>}
                              </div>
                              {r.locked ? (
                                <>
                                  <span id={id} className="break-all text-data text-muted" translate="no">
                                    {r.secret ? (r.set ? "•••••••• (set)" : "not set") : r.value || (r.missing && r.default) || "(empty)"}
                                  </span>
                                  <p className="m-0 text-caption text-faint">Decides what the host mounts or runs: change it in stackctl on the host.</p>
                                </>
                              ) : (
                              <div className="flex items-center gap-2">
                                <EnvField row={r} id={id} value={value} invalid={!!r.problem && !changed}
                                  onChange={(v) => setEdits((x) => ({ ...x, [r.key]: v }))} />
                                {r.key in edits && (
                                  <Tip label="Undo"><Button type="button" variant="ghost" aria-label={`Undo ${r.key}`}
                                    onClick={() => setEdits((x) => { const y = { ...x }; delete y[r.key]; return y; })}><Undo2 /></Button></Tip>
                                )}
                              </div>
                              )}
                              {r.description && <p className="m-0 text-caption text-faint">{r.description}</p>}
                            </li>
                          );
                        })}
                      </ul>
                    )}
                  </section>
                );
              })}
            </div>
            {hidden > 0 && !q && (
              <button type="button" onClick={() => setAll((a) => !a)} className="self-start text-caption text-muted underline underline-offset-2">
                {all ? "Hide the keys the stack sets itself" : `Show ${hidden} more keys the stack sets itself (agent counts, tokens, compose)`}
              </button>
            )}
            {shown.length === 0 && <p className="m-0 text-table text-muted">No key matches.</p>}
          </>
        )}
        <div className="flex flex-wrap items-center gap-2">
          <Button type="button" variant="primary" disabled={!worker || n === 0 || !!busy} onClick={save}>
            {busy === "save" ? <LoaderCircle className="animate-spin" /> : <Save />}{n ? `Save ${n === 1 ? "1 change" : `${n} changes`}` : "Save"}
          </Button>
          <Button type="button" variant={saved ? "primary" : "ghost"} disabled={!worker || n > 0 || !!busy} onClick={apply} aria-describedby="env-apply-why">
            {busy === "apply" ? <LoaderCircle className="animate-spin" /> : <Play />}Apply to the containers
          </Button>
          <span id="env-apply-why" className="text-caption text-faint">{n > 0 && "Save first, then apply. "}Saving writes .env only. Apply recreates the containers whose settings changed; agents end their sessions then. Changing BROKER_BIND, BROKER_ALLOW or BROKER_TOKEN can cut off this page.</span>
        </div>
      </div>
    </Card>
  );
}

// NOTIFY_STATUS: the badge per state of this browser (lib/webpush.js).
const NOTIFY_STATUS = {
  on: ["success", "On"], off: ["neutral", "Off"], denied: ["warning", "Blocked"],
  unsupported: ["neutral", "Not available"], unavailable: ["neutral", "Not available"],
};

// NotificationsCard: Web Push on this device (Mobile 6): what waits for you
// (questions, permissions, finished turns) as a notification that opens the
// item. The browser asks for the permission only after the click on Turn on.
export function NotificationsCard({ onSignedOut }) {
  const [s, setS] = useState(null); // { state, reason, publicKey, endpoint }
  const [busy, setBusy] = useState("");
  const [failure, setFailure] = useState("");
  const fail = useCallback((e) => { if (e instanceof SignedOut) onSignedOut(); else setFailure(e.message || "no answer"); }, [onSignedOut]);

  useEffect(() => { pushState().then(setS).catch(fail); }, [fail]);

  const run = (what, fn) => async () => {
    setBusy(what); setFailure("");
    try {
      const next = await fn();
      if (next) setS((x) => ({ ...x, reason: "", ...next }));
    } catch (e) { fail(e); } finally { setBusy(""); }
  };
  const turnOn = run("on", async () => {
    const next = await enablePush(s.publicKey);
    if (next.state === "denied") next.reason = "Notifications are blocked for this site. Allow them in the browser's site settings, then reload this page.";
    if (next.state === "off") next.reason = "The browser did not allow notifications. Turn them on again to be asked once more.";
    if (next.state === "on") toast("Notifications are on for this device.");
    return next;
  });
  const turnOff = run("off", async () => {
    const next = await disablePush();
    toast("Notifications are off for this device.");
    return next;
  });
  const sendTest = run("test", async () => {
    const r = await testPush(s.endpoint);
    if (!r.ok) throw new Error(`The push service refused the test: ${r.status} ${r.reason || ""}`.trim());
    toast("Test sent. It should arrive within a few seconds.");
  });

  const [tone, label] = NOTIFY_STATUS[s?.state] || ["neutral", "Checking"];
  return (
    <Card className="min-w-0">
      <CardHeader>
        <CardTitle>Notifications on this device</CardTitle>
        <Badge tone={tone} data-testid="notify-state">{label}</Badge>
      </CardHeader>
      <div className="flex flex-col gap-3 px-4 pb-4">
        <p className="m-0 text-table text-muted">A notification when something waits for you: a question, a permission, a finished turn. A tap opens it. Only for this browser; turn it on on each device you use.</p>
        {failure && <ErrorLine>{failure}</ErrorLine>}
        {!s && !failure && <p className="m-0 text-table text-muted">Checking this browser…</p>}
        {s?.reason && (
          <p className="m-0 flex items-start gap-1.5 text-table text-muted" data-testid="notify-reason">
            <TriangleAlert className="mt-0.5 size-4 shrink-0 text-warning" aria-hidden />{s.reason}
          </p>
        )}
        {(s?.state === "off" || s?.state === "on") && (
          <div className="flex flex-wrap gap-2">
            {s.state === "off" ? (
              <Button type="button" variant="primary" disabled={!!busy} onClick={turnOn}>
                {busy === "on" ? <LoaderCircle className="animate-spin" /> : <Bell />}Turn on
              </Button>
            ) : (
              <>
                <Button type="button" variant="ghost" disabled={!!busy} onClick={sendTest}>
                  {busy === "test" ? <LoaderCircle className="animate-spin" /> : <BellRing />}Send a test
                </Button>
                <Button type="button" variant="ghost" disabled={!!busy} onClick={turnOff}>
                  {busy === "off" ? <LoaderCircle className="animate-spin" /> : <BellOff />}Turn off
                </Button>
              </>
            )}
          </div>
        )}
      </div>
    </Card>
  );
}

// When: a relative time with the absolute one on hover; "never" without one.
function When({ at, never = "never" }) {
  if (!at) return <span className="text-faint">{never}</span>;
  return <span title={absFmt.format(new Date(at))}>{rel(at)} ago</span>;
}

// PushDevicesCard: every browser with notifications on, for admins
// (broker/webpush.go: GET and DELETE /api/webpush/subscriptions). Shows who and
// which device, never the push address or keys. Remove ends one, for example a
// device of someone who left; the browser stays subscribed at its push service
// but gets nothing more from this stack.
export function PushDevicesCard({ onSignedOut }) {
  const [subs, setSubs] = useState(null);
  const [failure, setFailure] = useState("");
  const [ask, setAsk] = useState(null);
  const [busy, setBusy] = useState("");
  const fail = useCallback((e) => { if (e instanceof SignedOut) onSignedOut(); else setFailure(e.message || "no answer"); }, [onSignedOut]);
  const load = useCallback(() => {
    setFailure("");
    return api("/api/webpush/subscriptions").then((d) => setSubs(d.subscriptions || [])).catch(fail);
  }, [fail]);
  useEffect(() => { load(); }, [load]);

  const remove = async () => {
    const s = ask;
    setAsk(null); setBusy(s.id); setFailure("");
    try {
      await api(`/api/webpush/subscriptions/${encodeURIComponent(s.id)}`, undefined, "DELETE");
      toast(`Notifications on ${s.device || "the device"} of ${s.user || "the inbox token"} are off.`);
      await load();
    } catch (e) { fail(e); } finally { setBusy(""); }
  };

  const columns = [
    { key: "device", header: "Device", card: "title", cell: (s) => s.device || <span className="text-faint">unnamed</span> },
    { key: "user", header: "User", cell: (s) => s.user || <span className="text-muted">inbox token</span> },
    { key: "created", header: "Since", cell: (s) => <When at={s.created} /> },
    { key: "lastOK", header: "Last delivered", cell: (s) => <When at={s.lastOK} never="not since the broker started" /> },
    { key: "lastError", header: "Last error", card: "body", className: "text-muted", cell: (s) => (s.lastError
      ? <span className="text-warning">{s.lastError}{s.failures > 1 ? ` (${s.failures} times in a row)` : ""}</span>
      : <span className="text-faint">none</span>) },
    { key: "remove", header: "Remove", label: "Remove", headClassName: "text-right", card: "body", className: "text-right",
      cell: (s) => (
        <Button type="button" size="sm" variant="ghost" disabled={!!busy} aria-label={`Remove ${s.device || "device"} of ${s.user || "the inbox token"}`} onClick={() => setAsk(s)}>
          {busy === s.id ? <LoaderCircle className="animate-spin" /> : <Trash2 />}Remove
        </Button>
      ) },
  ];
  return (
    <Card className="min-w-0">
      <CardHeader>
        <CardTitle>Devices with notifications</CardTitle>
        {subs && <span className="text-caption text-faint">{subs.length === 1 ? "1 device" : `${subs.length} devices`}</span>}
      </CardHeader>
      <div className="flex flex-col gap-3 pb-4">
        <p className="m-0 px-4 text-table text-muted">Every browser that turned notifications on, and who did. A device that fails five times in a row, or for three days, is dropped by itself; so is one whose user may no longer sign in.</p>
        {failure && <div className="px-4"><ErrorLine>{failure}</ErrorLine></div>}
        <DataTable columns={columns} rows={subs || []} rowKey={(s) => s.id} label="Devices with notifications" object="devices"
          status={subs ? "ready" : failure ? "error" : "loading"} error={failure} onRetry={load}
          empty={<p className="m-0 px-4 text-table text-muted">No device has notifications on.</p>} />
      </div>
      <ConfirmDialog open={!!ask} tone="danger" title={`Remove ${ask?.device || "this device"}?`} action="Remove" onConfirm={remove} onCancel={() => setAsk(null)}>
        {ask && `${ask.user || "The inbox token"}'s ${ask.device || "device"} gets no more notifications from this stack. They can turn them on again in Settings while they may sign in.`}
      </ConfirmDialog>
    </Card>
  );
}

export function SettingsPage({ admin, onSignedOut }) {
  return (
    <main id="main" className="flex w-full max-w-[960px] flex-col gap-4 p-3 sm:p-6">
      <header>
        <h1 className="m-0 text-page-title">Settings</h1>
        <p className="m-0 text-table text-muted">{admin ? "Notifications on this device and who has them on, connecting a phone and the stack's configuration." : "Notifications on this device."}</p>
      </header>
      <NotificationsCard onSignedOut={onSignedOut} />
      {admin === undefined && <p className="m-0 text-table text-muted">Checking your rights…</p>}
      {admin === false && <p className="m-0 text-table text-muted">Connecting a phone and the stack's configuration are for admins: sign in with the inbox token, or ask an admin to add you to BROKER_OIDC_ADMIN_EMAILS, BROKER_OIDC_ADMIN_GROUPS or BROKER_OIDC_ADMIN_ROLES.</p>}
      {admin && (
        <>
          <PushDevicesCard onSignedOut={onSignedOut} />
          <PhoneCard onSignedOut={onSignedOut} />
          <EnvCard onSignedOut={onSignedOut} />
        </>
      )}
    </main>
  );
}
