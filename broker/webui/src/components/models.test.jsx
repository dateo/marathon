import { describe, it, expect, afterEach, vi, beforeEach } from "vitest";
import { render, screen, cleanup, fireEvent, waitFor } from "@testing-library/react";

let answer = {};
const calls = [];
vi.mock("@/lib/api", () => ({
  SignedOut: class extends Error {},
  api: vi.fn(async (path, body, method) => { calls.push([path, body, method]); return path === "/api/llm/models" ? answer : null; }),
}));
const { ModelsSection } = await import("@/components/models");

// The local agents' model: what vLLM serves, which one they use, and a choice.

afterEach(cleanup);
beforeEach(() => { calls.length = 0; });

const served = { configured: true, model: "a", stale: false,
  models: [{ id: "a", maxModelLen: 32768 }, { id: "b", maxModelLen: 8192 }] };

describe("ModelsSection", () => {
  it("lists the models with their context and marks the current one", async () => {
    answer = served;
    render(<ModelsSection onSignedOut={() => {}} />);
    expect(await screen.findByText("32,768 tokens")).toBeTruthy();
    expect(screen.getByRole("radio", { name: "a" }).checked).toBe(true);
    expect(screen.getByRole("radio", { name: "b" }).checked).toBe(false);
  });

  it("choosing another model saves it and reloads", async () => {
    answer = served;
    render(<ModelsSection onSignedOut={() => {}} />);
    fireEvent.click(await screen.findByRole("radio", { name: "b" }));
    await waitFor(() => expect(calls).toContainEqual(["/api/llm/model", { model: "b" }, "PUT"]));
    await waitFor(() => expect(calls.filter((c) => c[0] === "/api/llm/models").length).toBe(2));
  });

  it("warns when the chosen model is no longer served", async () => {
    answer = { ...served, stale: true };
    render(<ModelsSection onSignedOut={() => {}} />);
    expect(await screen.findByText("The chosen model is no longer served; local agents use a until you choose.")).toBeTruthy();
  });

  it("says when no model server is configured", async () => {
    answer = { configured: false, models: [] };
    render(<ModelsSection onSignedOut={() => {}} />);
    expect(await screen.findByText("No local model server configured (VLLM_URL, VLLM_API_KEY in .env).")).toBeTruthy();
    expect(screen.queryByRole("radio")).toBeNull();
  });

  it("shows why vLLM could not be asked", async () => {
    answer = { configured: true, models: [], model: "", stale: false, error: "dial tcp: connection refused" };
    render(<ModelsSection onSignedOut={() => {}} />);
    expect(await screen.findByText(/connection refused/)).toBeTruthy();
  });
});
