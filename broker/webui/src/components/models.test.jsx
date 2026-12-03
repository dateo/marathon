import { describe, it, expect, afterEach, vi, beforeEach } from "vitest";
import { render, screen, cleanup, fireEvent, waitFor, within } from "@testing-library/react";

let answer = {};
const calls = [];
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path, body, method) => {
    calls.push([path, body, method]);
    if (path === "/api/llm") return answer;
    if (path === "/api/llm/server" && method === "PUT") return { id: "box" };
    return null;
  }),
}));
const { ModelsSection, speedHints } = await import("@/components/models");

// The local models: the servers (admins add, edit, remove them), the default
// model and each local agent's own choice.

afterEach(cleanup);
beforeEach(() => { calls.length = 0; });

const vllm = { id: "vllm", name: "vLLM", type: "vllm", url: "http://10.0.0.1:8000", hasKey: true, fromEnv: true,
  models: [{ id: "qwen", maxModelLen: 32768 }, { id: "llama", maxModelLen: 0 }] };
const box = { id: "box", name: "GPU box", type: "openai", url: "http://box:1234/v1", hasKey: false, fromEnv: false, models: [{ id: "phi", maxModelLen: 0 }] };
const overview = {
  configured: true, servers: [vllm, box],
  default: { choice: { server: "vllm", model: "qwen" }, server: "vllm", model: "qwen", stale: false },
  agents: [
    { agent: "claude-local-1", choice: null, server: "vllm", model: "qwen", stale: false },
    { agent: "claude-local-2", choice: { server: "box", model: "phi" }, server: "box", model: "phi", stale: false },
  ],
};

describe("ModelsSection", () => {
  it("shows the servers and each agent's choice", async () => {
    answer = overview;
    render(<ModelsSection onSignedOut={() => {}} />);
    expect(await screen.findByText("GPU box")).toBeTruthy();
    expect(screen.getByText("OpenAI-compatible")).toBeTruthy();
    expect(screen.getByText("2 models")).toBeTruthy();
    expect(screen.getByLabelText("Default").value).toBe(JSON.stringify(["vllm", "qwen"]));
    expect(screen.getByLabelText("claude-local-1").value).toBe("");
    expect(screen.getByLabelText("claude-local-2").value).toBe(JSON.stringify(["box", "phi"]));
    expect(within(screen.getByLabelText("Default")).getByRole("option", { name: "qwen (32,768 tokens)" })).toBeTruthy();
    // Not an admin: no server changes.
    expect(screen.queryByRole("button", { name: /Add a model server/ })).toBeNull();
    expect(screen.queryByRole("button", { name: "Edit GPU box" })).toBeNull();
  });

  it("chooses a model for one agent, and back to the default", async () => {
    answer = overview;
    render(<ModelsSection onSignedOut={() => {}} />);
    const sel = await screen.findByLabelText("claude-local-1");
    fireEvent.change(sel, { target: { value: JSON.stringify(["box", "phi"]) } });
    await waitFor(() => expect(calls).toContainEqual(["/api/llm/model", { agent: "claude-local-1", server: "box", model: "phi" }, "PUT"]));
    fireEvent.change(screen.getByLabelText("claude-local-2"), { target: { value: "" } });
    await waitFor(() => expect(calls).toContainEqual(["/api/llm/model", { agent: "claude-local-2" }, "PUT"]));
    fireEvent.change(screen.getByLabelText("Default"), { target: { value: JSON.stringify(["vllm", "llama"]) } });
    await waitFor(() => expect(calls).toContainEqual(["/api/llm/model", { agent: "", server: "vllm", model: "llama" }, "PUT"]));
  });

  it("lets admins add, edit and remove servers, not the one from .env", async () => {
    answer = overview;
    render(<ModelsSection admin onSignedOut={() => {}} />);
    expect(await screen.findByRole("button", { name: "Edit GPU box" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Edit vLLM" })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: /Add a model server/ }));
    const form = screen.getByRole("form", { name: "Add a model server" });
    fireEvent.change(within(form).getByLabelText("Name"), { target: { value: "Ollama" } });
    fireEvent.change(within(form).getByLabelText("Type"), { target: { value: "ollama" } });
    fireEvent.change(within(form).getByLabelText("URL"), { target: { value: "http://ollama:11434" } });
    fireEvent.click(within(form).getByRole("button", { name: /Add server/ }));
    await waitFor(() => expect(calls).toContainEqual(["/api/llm/server",
      { id: "", name: "Ollama", type: "ollama", url: "http://ollama:11434", key: "", keepKey: false }, "PUT"]));

    fireEvent.click(screen.getByRole("button", { name: "Edit GPU box" }));
    const edit = screen.getByRole("form", { name: "Edit GPU box" });
    expect(within(edit).getByLabelText("API key").value).toBe("");
    fireEvent.click(within(edit).getByRole("button", { name: /Save/ }));
    await waitFor(() => expect(calls).toContainEqual(["/api/llm/server",
      { id: "box", name: "GPU box", type: "openai", url: "http://box:1234/v1", key: "", keepKey: true }, "PUT"]));

    fireEvent.click(screen.getByRole("button", { name: "Remove GPU box" }));
    fireEvent.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Remove GPU box" }));
    await waitFor(() => expect(calls).toContainEqual(["/api/llm/server?id=box", undefined, "DELETE"]));
  });

  it("explains an empty setup and a server that does not answer", async () => {
    answer = { configured: false, servers: [], agents: [] };
    render(<ModelsSection admin onSignedOut={() => {}} />);
    expect(await screen.findByText(/No model server yet/)).toBeTruthy();
    cleanup();
    answer = { ...overview, servers: [{ ...box, models: [], error: "dial tcp: connection refused" }], agents: [] };
    render(<ModelsSection onSignedOut={() => {}} />);
    expect(await screen.findByText("Not reachable")).toBeTruthy();
    expect(screen.getByText("dial tcp: connection refused")).toBeTruthy();
  });
});

describe("How fast they answer", () => {
  const slow = { agent: "claude-local-1", requests: 12, failed: 1, firstMs: 9200, totalMs: 14000, input: 18000,
    cachedShare: 0.1, promptPerSec: 1900, outputPerSec: 8.5 };
  it("shows each agent's medians and rates", async () => {
    answer = { ...overview, stats: [slow] };
    render(<ModelsSection onSignedOut={() => {}} />);
    const sec = await screen.findByRole("region", { name: "How fast the local models answer" });
    expect(within(sec).getByText("last 12 requests, 1 failed")).toBeTruthy();
    expect(within(sec).getByText("9.2 s")).toBeTruthy();
    expect(within(sec).getByText("18,000 tokens")).toBeTruthy();
    expect(within(sec).getByText("8.5 tokens/s")).toBeTruthy();
    expect(within(sec).getByText("10 %")).toBeTruthy();
  });
  it("says what the numbers suggest, only with enough requests", () => {
    const h = speedHints(slow).join(" ");
    expect(h).toMatch(/prefix cache/);
    expect(h).toMatch(/reading the prompt is the slow part/);
    expect(h).toMatch(/quantized/);
    expect(speedHints({ ...slow, cachedShare: -1 }).join(" ")).toMatch(/does not report/);
    expect(speedHints({ ...slow, requests: 2 })).toEqual([]);
    expect(speedHints({ ...slow, cachedShare: 0.9, firstMs: 800, outputPerSec: 40 })).toEqual([]);
  });
});
