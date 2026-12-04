import { describe, it, expect } from "vitest";
import { composeMessage, fileToBase64, filesFrom, hasFiles, isImage, splitAttached } from "@/lib/uploads";

describe("composeMessage and splitAttached", () => {
  const files = [{ path: "/home/dev/chat-uploads/s/photo.png" }, { path: "" }, { path: "/home/dev/chat-uploads/s/log.txt" }];
  it("adds one Attached line per uploaded file", () => {
    expect(composeMessage("  Look at this  ", files)).toBe("Look at this\n\nAttached: /home/dev/chat-uploads/s/photo.png\nAttached: /home/dev/chat-uploads/s/log.txt");
    expect(composeMessage("", files.slice(0, 1))).toBe("Attached: /home/dev/chat-uploads/s/photo.png");
    expect(composeMessage("just text", [])).toBe("just text");
  });
  it("finds the files again in a sent message", () => {
    expect(splitAttached(composeMessage("Look at this", files))).toEqual({
      text: "Look at this",
      files: [{ path: "/home/dev/chat-uploads/s/photo.png", name: "photo.png" }, { path: "/home/dev/chat-uploads/s/log.txt", name: "log.txt" }],
    });
    expect(splitAttached("Attached: relative/path is text")).toEqual({ text: "Attached: relative/path is text", files: [] });
  });
});

describe("files of a drop or paste", () => {
  it("keeps files, not text", () => {
    const f = new File(["x"], "a.png", { type: "image/png" });
    const dt = { types: ["Files", "text/plain"], items: [{ kind: "string" }, { kind: "file", getAsFile: () => f }] };
    expect(filesFrom(dt)).toEqual([f]);
    expect(hasFiles(dt)).toBe(true);
    expect(hasFiles({ types: ["text/plain"] })).toBe(false);
    expect(filesFrom({ files: [f] })).toEqual([f]);
  });
  it("knows pictures by type or name", () => {
    expect(isImage({ type: "image/jpeg" })).toBe(true);
    expect(isImage({ type: "", name: "IMG_1.HEIC" })).toBe(true);
    expect(isImage({ type: "application/pdf", name: "a.pdf" })).toBe(false);
  });
  it("reads a file as base64", async () => {
    expect(await fileToBase64(new File(["hello"], "a.txt", { type: "text/plain" }))).toBe(btoa("hello"));
  });
});
