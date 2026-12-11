export class SignedOut extends Error {}

// Same-origin JSON API of the session broker (cookie session).
// api calls the broker: GET without a body, POST with one, or the given
// method (PATCH, DELETE). Always as JSON: the broker refuses other changes.
// signal (an AbortSignal) ends a request that takes too long.
export async function api(path, body, method, signal) {
  const opts = { credentials: "same-origin", headers: { "Content-Type": "application/json" }, signal };
  if (body !== undefined) Object.assign(opts, { method: "POST", body: JSON.stringify(body) });
  if (method) opts.method = method;
  const r = await fetch(path, opts);
  if (r.status === 401) throw new SignedOut();
  const text = await r.text();
  const data = text ? JSON.parse(text) : null;
  if (!r.ok) throw new Error((data && data.error) || r.statusText);
  return data;
}

export async function signIn(token) {
  const r = await fetch("/api/login", {
    method: "POST", credentials: "same-origin",
    headers: { "Content-Type": "application/json" }, body: JSON.stringify({ token }),
  });
  return r.ok;
}

export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
