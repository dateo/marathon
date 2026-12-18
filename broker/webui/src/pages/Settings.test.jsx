import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, fireEvent, cleanup, within } from "@testing-library/react";

// Settings (admins): the phone sign-in code is shown only on request, and the
// .env editor sends only what changed, a secret only when typed.

const calls = [];
let env, phone, job;
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  sleep: () => new Promise((r) => setTimeout(r, 1)),
  api: vi.fn(async (path, body) => {
    calls.push({ path, body });
    if (path === "/api/env") return env;
    if (path === "/api/phone") return phone;
    if (path === "/api/env/save") return { id: "j1", state: "queued" };
    if (path === "/api/containers/action") return { id: "j2", state: "queued" };
    if (path.startsWith("/api/containers/job")) return { job };
    return {};
  }),
}));
vi.mock("@/lib/clipboard", () => ({ copyText: vi.fn(async () => true) }));
// Notifications on this device: Settings.notify.test.jsx.
vi.mock("@/lib/webpush", () => ({ pushState: async () => ({ state: "unsupported", reason: "not in tests" }) }));

const { SettingsPage, EnvCard, PhoneCard, changes, rowStatus } = await import("@/pages/Settings");
const { copyText } = await import("@/lib/clipboard");

afterEach(() => { cleanup(); calls.length = 0; });

// Groups start closed (unless a value in them is wrong): open one by its heading.
const openGroup = async (title, root = screen) => fireEvent.click(await root.findByRole("button", { name: new RegExp(`^${title}`) }));

const rows = [
  { key: "DOCKER_REGISTRY", value: "docker.io", set: true, description: "Registry for Docker Hub" },
  { key: "BROKER_TOKEN", secret: true, set: true },
  { key: "AGENT_DISPLAY_MODE", set: false, missing: true, default: "email" },
  { key: "COMPOSE_PROFILES", value: "instances-9", set: true, problem: "must be instances-1 … instances-5" },
];

describe("helpers", () => {
  it("rowStatus as the Env tab", () => {
    expect(rowStatus(rows[0])).toEqual({ tone: "success", text: "OK" });
    expect(rowStatus(rows[2]).text).toBe("Missing (default email)");
    expect(rowStatus(rows[3])).toEqual({ tone: "danger", text: "Must be instances-1 … instances-5" });
    expect(rowStatus({ key: "X_TOKEN", secret: true, set: false }).text).toBe("Not set");
  });
  it("changes: only what differs; a secret only when typed", () => {
    expect(changes(rows, { DOCKER_REGISTRY: " docker.io ", BROKER_TOKEN: "", AGENT_DISPLAY_MODE: "email" }))
      .toEqual({ AGENT_DISPLAY_MODE: "email" });
    expect(changes(rows, { DOCKER_REGISTRY: "registry.example", BROKER_TOKEN: "n3w" }))
      .toEqual({ DOCKER_REGISTRY: "registry.example", BROKER_TOKEN: "n3w" });
  });
});

describe("EnvCard", () => {
  it("shows a locked key read-only and never sends it", async () => {
    const locked = [
      { key: "HOST_SSH_PATH", value: "/home/u/.ssh", set: true, locked: true },
      { key: "BROKER_BIND", value: "127.0.0.1", set: true },
    ];
    expect(changes(locked, { HOST_SSH_PATH: "/", BROKER_BIND: "0.0.0.0" })).toEqual({ BROKER_BIND: "0.0.0.0" });
    env = { env: { path: ".env", rows: locked }, hostWorker: true, workerOutdated: false };
    render(<EnvCard onSignedOut={() => {}} />);
    await openGroup("Host and folders");
    expect(await screen.findByText("/home/u/.ssh")).toBeTruthy();
    expect(screen.getByText(/change it in stackctl on the host/)).toBeTruthy();
    expect(screen.queryByRole("textbox", { name: "HOST_SSH_PATH" })).toBeNull();
  });

  it("never shows a secret, saves the changes, then offers Apply", async () => {
    env = { env: { path: ".env", rows }, hostWorker: true, workerOutdated: false };
    job = { id: "j1", state: "done" };
    render(<EnvCard onSignedOut={() => {}} />);
    await openGroup("Web UI and access");
    await openGroup("Host and folders");
    const token = await screen.findByLabelText("BROKER_TOKEN");
    expect(token.type).toBe("password");
    expect(token.value).toBe("");
    expect(token.placeholder).toMatch(/set; leave empty/);
    expect(screen.getByText("Must be instances-1 … instances-5")).toBeTruthy();

    const save = screen.getByRole("button", { name: /^Save/ });
    expect(save.disabled).toBe(true);
    fireEvent.change(screen.getByLabelText("DOCKER_REGISTRY"), { target: { value: "registry.example" } });
    fireEvent.change(token, { target: { value: "n3w" } });
    expect(screen.getByRole("button", { name: "Save 2 changes" }).disabled).toBe(false);
    expect(screen.getByRole("button", { name: /Apply/ }).disabled).toBe(true); // save first
    fireEvent.click(screen.getByRole("button", { name: "Save 2 changes" }));
    await vi.waitFor(() => expect(calls.filter((c) => c.path === "/api/env").length).toBe(2));
    expect(calls.find((c) => c.path === "/api/env/save").body).toEqual({ set: { DOCKER_REGISTRY: "registry.example", BROKER_TOKEN: "n3w" } });

    const apply = screen.getByRole("button", { name: /Apply/ });
    await vi.waitFor(() => expect(apply.disabled).toBe(false));
    fireEvent.click(apply);
    await vi.waitFor(() => expect(location.hash).toBe("#/containers/job/j2"));
    expect(calls.find((c) => c.path === "/api/containers/action").body).toEqual({ action: "apply" });
  });

  it("filters and shows the worker's failure", async () => {
    env = { env: { path: ".env", rows }, hostWorker: true };
    job = { id: "j1", state: "failed", error: "nothing saved: COMPOSE_PROFILES: must be instances-1 … instances-5" };
    render(<EnvCard onSignedOut={() => {}} />);
    await openGroup("Web UI and access");
    await screen.findByLabelText("BROKER_TOKEN");
    fireEvent.change(screen.getByLabelText("Filter .env"), { target: { value: "hub" } });
    expect(screen.queryByLabelText("BROKER_TOKEN")).toBeNull();
    fireEvent.change(screen.getByLabelText("DOCKER_REGISTRY"), { target: { value: "x" } });
    fireEvent.click(screen.getByRole("button", { name: "Save 1 change" }));
    await screen.findByText(/nothing saved/);
  });

  it("without a worker nothing can be saved", async () => {
    env = { env: null, hostWorker: false };
    render(<EnvCard onSignedOut={() => {}} />);
    await screen.findByText(/No host worker is connected/);
  });
});

describe("EnvCard fields", () => {
  it("draws a switch, a drop-down and a number field as the worker describes them", async () => {
    env = { hostWorker: true, env: { path: ".env", rows: [
      { key: "SPEECH_TO_TEXT", value: "off", set: true, input: { type: "switch", choices: [{ value: "off" }, { value: "on" }] } },
      { key: "WHISPER_MODEL", value: "small", set: true, input: { type: "choice", choices: [{ value: "base" }, { value: "small", label: "about 3 s" }] } },
      { key: "WHISPER_THREADS", value: "8", set: true, input: { type: "number", min: 1, max: 64 } },
      { key: "AGENT_DISPLAY_MODE", missing: true, set: false, default: "email", input: { type: "choice", choices: [{ value: "email" }, { value: "manual" }] } },
    ] } };
    render(<EnvCard onSignedOut={() => {}} />);
    await openGroup("Speech to text");
    const sw = await screen.findByRole("switch");
    expect(sw.getAttribute("aria-checked")).toBe("false");
    fireEvent.click(sw);
    expect(sw.getAttribute("aria-checked")).toBe("true");
    const model = screen.getByLabelText("WHISPER_MODEL");
    expect(model.tagName).toBe("SELECT");
    expect([...model.options].map((o) => o.textContent)).toEqual(["base", "small · about 3 s"]);
    fireEvent.change(model, { target: { value: "base" } });
    const threads = screen.getByLabelText("WHISPER_THREADS");
    expect([threads.type, threads.min, threads.max]).toEqual(["number", "1", "64"]);
    fireEvent.change(threads, { target: { value: "4" } });
    await openGroup("Agents");
    expect(screen.getByLabelText("AGENT_DISPLAY_MODE").value).toBe("email"); // the default, until chosen
    fireEvent.click(screen.getByRole("button", { name: "Save 3 changes" }));
    await vi.waitFor(() => expect(calls.find((c) => c.path === "/api/env/save")?.body)
      .toEqual({ set: { SPEECH_TO_TEXT: "on", WHISPER_MODEL: "base", WHISPER_THREADS: "4" } }));
  });
  it("keeps a value that is not one of the choices visible", async () => {
    env = { hostWorker: true, env: { path: ".env", rows: [
      { key: "WHISPER_MODEL", value: "tiny", set: true, problem: "base | small", input: { type: "choice", choices: [{ value: "base" }, { value: "small" }] } },
    ] } };
    render(<EnvCard onSignedOut={() => {}} />);
    const model = await screen.findByLabelText("WHISPER_MODEL");
    expect(model.value).toBe("tiny");
    expect(model.options[0].textContent).toBe("tiny (not one of the choices)");
  });
});

describe("PhoneCard", () => {
  it("shows the code only on request and copies the link", async () => {
    phone = { address: "http://10.8.0.2:8791/", loopback: false, allow: "10.8.0.11", link: "http://10.8.0.2:8791/#token=t", qr: "<svg/>" };
    render(<PhoneCard onSignedOut={() => {}} />);
    await screen.findByText("http://10.8.0.2:8791/");
    expect(screen.getByText("this machine and 10.8.0.11")).toBeTruthy();
    expect(screen.queryByRole("img")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /Show the QR code/ }));
    expect(screen.getByRole("img").getAttribute("src")).toBe("data:image/svg+xml;charset=utf-8,%3Csvg%2F%3E");
    fireEvent.click(screen.getByRole("button", { name: /Copy sign-in link/ }));
    await vi.waitFor(() => expect(copyText).toHaveBeenCalledWith("http://10.8.0.2:8791/#token=t"));
  });

  it("warns on a loopback address and has no code with SSO only", async () => {
    phone = { address: "http://127.0.0.1:8791/", loopback: true, link: "x", qr: "<svg/>" };
    render(<PhoneCard onSignedOut={() => {}} />);
    await screen.findByText(/Only this machine can open this address/);
    cleanup();
    phone = { oidcOnly: true };
    render(<PhoneCard onSignedOut={() => {}} />);
    await screen.findByText(/SSO only/);
    expect(screen.queryByRole("button", { name: /Show the QR code/ })).toBeNull();
  });
});

describe("PhoneCard with SSO", () => {
  it("offers the address for SSO first, then the token link", async () => {
    phone = { address: "http://10.8.0.2:8791/", loopback: false, sso: true, addressQr: "<svg id=\"a\"/>",
      link: "http://10.8.0.2:8791/#token=t", qr: "<svg id=\"t\"/>" };
    render(<PhoneCard onSignedOut={() => {}} />);
    await screen.findByText("http://10.8.0.2:8791/");
    expect(screen.getByRole("radio", { name: "SSO sign-in" }).getAttribute("aria-checked")).toBe("true");
    fireEvent.click(screen.getByRole("button", { name: /Show the QR code/ }));
    expect(decodeURIComponent(screen.getByRole("img").getAttribute("src"))).toContain('id="a"');
    fireEvent.click(screen.getByRole("button", { name: /Copy address/ }));
    await vi.waitFor(() => expect(copyText).toHaveBeenCalledWith("http://10.8.0.2:8791/"));
    fireEvent.click(screen.getByRole("radio", { name: "Token sign-in" }));
    expect(decodeURIComponent(screen.getByRole("img").getAttribute("src"))).toContain('id="t"');
    expect(screen.getByRole("button", { name: /Copy sign-in link/ })).toBeTruthy();
  });

  it("shows the SSO code when SSO is the only way in", async () => {
    phone = { address: "http://10.8.0.2:8791/", oidcOnly: true, sso: true, addressQr: "<svg/>" };
    render(<PhoneCard onSignedOut={() => {}} />);
    await screen.findByText(/SSO only/);
    expect(screen.queryByRole("radio")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /Show the QR code/ }));
    expect(screen.getByRole("img", { name: /SSO sign-in/ })).toBeTruthy();
  });
});

describe("SettingsPage", () => {
  it("shows a non-admin only the notifications", () => {
    render(<SettingsPage admin={false} onSignedOut={() => {}} />);
    expect(screen.getByRole("heading", { name: "Notifications on this device" })).toBeTruthy();
    expect(screen.getByText(/are for admins/)).toBeTruthy();
    expect(calls).toEqual([]);
  });
  it("loads the admin cards for an admin", async () => {
    env = { env: { path: ".env", rows }, hostWorker: true };
    phone = { oidcOnly: true };
    const { container } = render(<SettingsPage admin onSignedOut={() => {}} />);
    await openGroup("Web UI and access", within(container));
    await within(container).findByLabelText("BROKER_TOKEN");
    expect(calls.map((c) => c.path).sort()).toEqual(["/api/env", "/api/phone", "/api/webpush/subscriptions"]);
  });
});
