import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, fireEvent, cleanup, waitFor } from "@testing-library/react";

// Sign-in settings: import the provider, never show the secret, save through
// the host worker with only what the form holds.

// jsdom has no ResizeObserver; the Radix checkbox measures itself with one.
globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} };

const calls = [];
let settings;
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  sleep: () => new Promise((r) => setTimeout(r, 1)),
  api: vi.fn(async (path, body) => {
    calls.push({ path, body });
    if (path === "/api/oidc/settings") return settings;
    if (path === "/api/phone") return { address: "http://10.8.0.2:8791/", loopback: false, allow: "", link: "http://10.8.0.2:8791/#token=t", qr: "<svg/>" };
    if (path === "/api/oidc/discover") {
      return { issuer: "https://kc.example/realms/m", authorization_endpoint: "https://kc.example/realms/m/auth",
        token_endpoint: "https://kc.example/realms/m/token", jwks_uri: "https://kc.example/realms/m/certs", warnings: ["No end_session_endpoint."] };
    }
    if (path === "/api/oidc/save") return { id: "j1", state: "queued" };
    if (path.startsWith("/api/containers/job")) return { job: { id: "j1", state: "failed", error: "stop here" } };
    return {};
  }),
}));

const { SignInSettingsPage } = await import("@/pages/SignInSettings");

afterEach(() => { cleanup(); calls.length = 0; });

const base = (over = {}) => ({
  settings: { issuer: "", clientId: "", hasSecret: false, redirectUrl: "", allowEmails: "", allowGroups: "", allowRoles: "", only: false, sessionHours: 12, ...over },
  active: false, suggestedRedirect: "http://10.8.0.2:8791/api/oidc/callback", hostWorker: true,
});

describe("SignInSettingsPage", () => {
  it("offers the phone sign-in code at the top", async () => {
    settings = base();
    render(<SignInSettingsPage onSignedOut={() => {}} />);
    await screen.findByText("http://10.8.0.2:8791/");
    fireEvent.click(screen.getByRole("button", { name: /Show the QR code/ }));
    expect(screen.getByRole("img", { name: /QR code/ })).toBeTruthy();
  });

  it("imports the provider and saves the typed client", async () => {
    settings = base();
    render(<SignInSettingsPage onSignedOut={() => {}} />);
    await screen.findByText(/Only the inbox token signs in/);
    expect(screen.getByLabelText("Redirect URL").value).toBe("http://10.8.0.2:8791/api/oidc/callback");

    fireEvent.change(screen.getByLabelText(/Issuer, Well-Known URL/), { target: { value: "https://kc.example/realms/m/.well-known/openid-configuration" } });
    fireEvent.click(screen.getByRole("button", { name: "Import" }));
    await screen.findByText("https://kc.example/realms/m/certs");
    expect(screen.getByText("No end_session_endpoint.")).toBeTruthy();
    expect(calls.find((c) => c.path === "/api/oidc/discover").body.source).toContain("/.well-known/openid-configuration");

    const save = screen.getByRole("button", { name: /Save and restart/ });
    fireEvent.change(screen.getByLabelText("Client ID"), { target: { value: "marathon" } });
    fireEvent.change(screen.getByLabelText("Client secret"), { target: { value: "s3cret" } });
    expect(save.disabled).toBe(true); // nobody allowed yet
    fireEvent.change(screen.getByLabelText("Roles"), { target: { value: "inbox-user" } });
    expect(save.disabled).toBe(false);
    fireEvent.click(save);
    await screen.findByText("stop here");
    const sent = calls.find((c) => c.path === "/api/oidc/save").body;
    expect(sent).toMatchObject({ issuer: "https://kc.example/realms/m", clientId: "marathon", clientSecret: "s3cret", allowRoles: "inbox-user", sessionHours: 12 });
  });

  it("keeps an existing secret without showing it", async () => {
    settings = { ...base({ issuer: "https://kc.example/realms/m", clientId: "marathon", hasSecret: true, allowRoles: "inbox-user", redirectUrl: "https://inbox.example/api/oidc/callback" }), active: true };
    render(<SignInSettingsPage onSignedOut={() => {}} />);
    await screen.findByText("OIDC on");
    const secret = screen.getByLabelText("Client secret");
    expect(secret.value).toBe("");
    expect(screen.getByText(/A secret is set/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: /Save and restart/ }));
    await waitFor(() => expect(calls.find((c) => c.path === "/api/oidc/save")).toBeTruthy());
    expect(calls.find((c) => c.path === "/api/oidc/save").body.clientSecret).toBe("");
    expect(screen.getByRole("button", { name: /Switch OIDC off/ })).toBeTruthy();
  });

  it("tells to rebuild an outdated host worker", async () => {
    settings = { ...base(), hostWorker: true, workerOutdated: true };
    render(<SignInSettingsPage onSignedOut={() => {}} />);
    await screen.findByText(/older than the broker/);
    expect(screen.queryByText(/No host worker is connected/)).toBeNull();
    expect(screen.getByRole("button", { name: /Save and restart/ }).disabled).toBe(true);
  });

  it("cannot save without a host worker", async () => {
    settings = { ...base(), hostWorker: false };
    render(<SignInSettingsPage onSignedOut={() => {}} />);
    const why = await screen.findByText("Saving is off. No host worker is connected.");
    const save = screen.getByRole("button", { name: /Save and restart/ });
    expect(save.disabled).toBe(true);
    expect(document.getElementById(save.getAttribute("aria-describedby"))).toBe(why); // the reason is text, not a tooltip
  });
});
