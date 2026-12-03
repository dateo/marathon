import { describe, it, expect } from "vitest";
import { chatHash } from "@/lib/format";

// The conversation's back arrow returns to the page it was opened from.

describe("chatHash", () => {
  it("remembers the page it was opened from", () => {
    expect(chatHash("claude-1", "a1", "#/inbox/r/x1")).toBe("#/chat/claude-1/a1?from=%23%2Finbox%2Fr%2Fx1");
    expect(chatHash("claude-1", "a1", "#/sessions?q=db&live=1")).toBe("#/chat/claude-1/a1?from=%23%2Fsessions%3Fq%3Ddb%26live%3D1");
  });

  it("keeps the first conversation's from when going from one conversation to another", () => {
    expect(chatHash("claude-1", "a1", "#/chat/claude-2/b1?from=%23%2Fagents")).toBe("#/chat/claude-1/a1?from=%23%2Fagents");
    expect(chatHash("claude-1", "a1", "#/chat/claude-2/b1")).toBe("#/chat/claude-1/a1");
  });

  it("takes the terminal's back link and ignores what is not a page of the app", () => {
    expect(chatHash("claude-1", "a1", "/#/agents")).toBe("#/chat/claude-1/a1?from=%23%2Fagents");
    expect(chatHash("claude-1", "a1", "/#/chat/claude-2/b1?from=%23%2Fusage")).toBe("#/chat/claude-1/a1?from=%23%2Fusage");
    expect(chatHash("claude-1", "a1", "")).toBe("#/chat/claude-1/a1");
    expect(chatHash("claude-1", "a1", "javascript:alert(1)")).toBe("#/chat/claude-1/a1");
  });
});

describe("the chat route's from", () => {
  it("is used only when it is a page of the app other than a conversation", async () => {
    const { parseRoute } = await import("@/App");
    expect(parseRoute(chatHash("claude-1", "a1", "#/agents")).chat).toEqual({ agent: "claude-1", id: "a1", from: "#/agents" });
    expect(parseRoute("#/chat/claude-1/a1?from=javascript%3Aalert(1)").chat.from).toBe("");
    expect(parseRoute("#/teams/new?agent=claude-3&team=t_1").panel).toEqual({ type: "new", agent: "claude-3", team: "t_1" });
    expect(parseRoute("#/chat/claude-1/a1?from=%23%2Fchat%2Fclaude-2%2Fb1").chat.from).toBe("");
    expect(parseRoute("#/chat/claude-1/a1").chat.from).toBe("");
  });
});
