import { useEffect, useRef, useState } from "react";
import { CircleX, Eye, EyeOff, LogIn, TriangleAlert } from "lucide-react";
import { Button } from "@/components/ui/button";
import { signIn } from "@/lib/api";

// dateo LoginPage, for the inbox token: who you sign in to (brand pane with the
// node identity), how (SSO and/or one secret field), errors above the field.
// Two panes from 1024px, below that a 96px band and the form. SSO (OIDC) is a
// plain navigation to the broker, which sends the browser to the provider and
// back; the token (BROKER_TOKEN) is what stackctl hands out as a sign-in link
// and QR code, unless BROKER_OIDC_ONLY switched it off.

// Why an SSO sign-in came back without a session (oidc.go, signInFailed).
const ssoErrors = {
  forbidden: "You signed in at the provider, but this stack does not allow your account. Ask its owner for one of the allowed roles or groups, or to add your verified e-mail address (BROKER_OIDC_ALLOW_ROLES, BROKER_OIDC_ALLOW_GROUPS, BROKER_OIDC_ALLOW_EMAILS).",
  denied: "The sign-in provider did not sign you in. Try again.",
  state: "The sign-in took too long or was started in another tab. Try again.",
  provider: "The sign-in provider cannot be reached from the stack right now. Try again in a moment, or check BROKER_OIDC_ISSUER.",
  exchange: "The stack could not complete the sign-in with the provider. Try again; if it keeps failing, check the client secret.",
  token: "The provider's answer could not be verified, so nobody was signed in. Try again.",
};

// The reason code once, then off the address bar so a reload does not repeat it.
function takeSsoError() {
  const q = new URLSearchParams(location.search);
  const code = q.get("signin_error");
  if (!code) return "";
  q.delete("signin_error");
  history.replaceState(null, "", location.pathname + (q.size ? `?${q}` : "") + location.hash);
  return ssoErrors[code] || "The sign-in did not work. Try again.";
}

function useNode() {
  const [node, setNode] = useState(null);
  useEffect(() => {
    fetch("/api/node", { credentials: "same-origin" }).then((r) => (r.ok ? r.json() : null)).then(setNode).catch(() => setNode(null));
  }, []);
  return node;
}

// The marathon lockup with the dateo endorsement (dateo Logo rules: the sign-in
// page carries "by dateo"), in its dark-ground colours: the pane is nav-bg in
// both themes.
function Wordmark() {
  return <img src="/brand/marathon-wordmark-by-dateo-dark.svg" alt="marathon by dateo" width="163" height="48" className="h-10 w-auto lg:h-12" />;
}

export function LoginPage({ message, onSignedIn }) {
  const node = useNode();
  const [token, setToken] = useState("");
  const [show, setShow] = useState(false);
  const [caps, setCaps] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(() => takeSsoError() || message || "");
  const sso = !!node?.sso;
  const tokenSignIn = node ? node.tokenSignIn !== false : true;
  const input = useRef(null);

  const submit = async (e) => {
    e.preventDefault();
    if (!token.trim()) {
      setError("Enter the inbox token, or open the sign-in link from stackctl.");
      input.current?.focus();
      return;
    }
    setBusy(true);
    const ok = await signIn(token.trim()).catch(() => false);
    setBusy(false);
    if (!ok) {
      setError("This token does not match the stack's BROKER_TOKEN. Nothing was changed. Copy the sign-in link again in stackctl (Inbox tab, w) or scan its QR code.");
      input.current?.focus();
      return;
    }
    setToken("");
    onSignedIn();
  };

  const facts = [
    ["Node", node?.node || "—"],
    ["Address", node?.address || location.host],
    ["Your device", node?.client || "—"],
  ];

  return (
    <div className="grid min-h-dvh grid-rows-[auto_1fr] bg-surface lg:grid-cols-12 lg:grid-rows-1">
      <aside className="flex h-24 items-center bg-nav px-6 text-nav-fg lg:col-span-5 lg:h-auto lg:flex-col lg:items-start lg:p-10">
        <Wordmark />
        <dl className="m-0 mt-auto hidden grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-table lg:grid">
          {facts.map(([k, v]) => [
            <dt key={`k${k}`} className="text-nav-fg/70">{k}</dt>,
            <dd key={`v${k}`} className="m-0 font-mono text-[12.5px] text-nav-active" translate="no">{v}</dd>,
          ])}
        </dl>
      </aside>

      <main id="main" className="flex flex-col justify-center px-6 py-10 lg:col-span-7 lg:px-18">
        <form onSubmit={submit} noValidate className="mx-auto flex w-full max-w-[380px] flex-col gap-4">
          <div>
            <h1 className="m-0 text-[24px] leading-8 font-semibold tracking-[-0.01em]">Sign in</h1>
            <p className="m-0 mt-0.5 text-body text-muted">to {node?.node ? <span translate="no">{node.node}</span> : "the stack inbox"}</p>
          </div>

          {error && (
            <div role="alert" className="flex items-start gap-2.5 rounded-md border border-danger-soft bg-danger-soft px-3 py-2.5 text-table text-fg">
              <CircleX className="mt-px size-4 shrink-0 text-danger" aria-hidden />
              <p className="m-0">{error}</p>
            </div>
          )}

          {sso && (
            <Button asChild variant="primary" className="h-10 w-full text-[14px] no-underline">
              <a href="/api/oidc/login"><LogIn aria-hidden />Sign in with SSO</a>
            </Button>
          )}
          {sso && tokenSignIn && (
            <div className="flex items-center gap-3 text-caption text-faint" aria-hidden>
              <span className="h-px flex-1 bg-line" />or with the inbox token<span className="h-px flex-1 bg-line" />
            </div>
          )}

          {tokenSignIn && <>
          {/* For password managers: the token is the "password" of this inbox. */}
          <input type="text" name="username" autoComplete="username" value="claude-stack-inbox" readOnly hidden />
          <div className="flex flex-col gap-1.5">
            <label htmlFor="token" className="text-label">Inbox token</label>
            <div className="relative">
              <input ref={input} id="token" name="token" type={show ? "text" : "password"} autoComplete="current-password"
                spellCheck={false} autoCapitalize="off" autoFocus={!sso} value={token} aria-invalid={!!error || undefined}
                aria-describedby="token-help"
                onChange={(e) => setToken(e.target.value)}
                onKeyUp={(e) => setCaps(e.getModifierState?.("CapsLock") || false)}
                className={`h-10 w-full rounded-md border bg-surface pl-3 pr-11 text-body text-fg outline-none placeholder:text-faint focus-visible:border-brand focus-visible:outline-2 focus-visible:outline-offset-0 focus-visible:outline-brand/30 ${error ? "border-danger" : "border-line-strong"}`}
                placeholder="64 hexadecimal characters…" />
              <Button type="button" variant="ghost" size="icon" className="absolute right-1 top-1"
                aria-label={show ? "Hide token" : "Show token"} title={show ? "Hide token" : "Show token"} onClick={() => setShow((s) => !s)}>
                {show ? <EyeOff /> : <Eye />}
              </Button>
            </div>
            {caps && <span className="flex items-center gap-1.5 text-caption text-warning"><TriangleAlert className="size-3.5" aria-hidden />Caps Lock is on</span>}
            <span id="token-help" className="text-caption text-faint">
              BROKER_TOKEN from the stack's .env. Faster: the sign-in link or QR code in stackctl, Inbox tab, w.
            </span>
          </div>

          <Button variant={sso ? "default" : "primary"} type="submit" disabled={busy} className="h-10 w-full text-[14px]">{busy ? "Signing in…" : sso ? "Sign in with token" : "Sign in"}</Button>
          </>}

          <div className="mt-2 flex justify-between gap-3 text-caption text-faint">
            <span translate="no">marathon</span>
            {node?.client && <span className="lg:hidden">Your device: <span className="font-mono">{node.client}</span></span>}
          </div>
        </form>
      </main>
    </div>
  );
}
