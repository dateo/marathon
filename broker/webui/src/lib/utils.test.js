import { describe, expect, it } from "vitest";
import { cn } from "@/lib/utils";

describe("cn", () => {
  it("keeps a type style next to a colour (the button's text-label stays)", () => {
    expect(cn("text-label text-fg")).toBe("text-label text-fg");
    expect(cn("text-table text-fg", "text-data")).toBe("text-fg text-data");
  });
  it("lets a later layer or duration token replace an earlier one", () => {
    expect(cn("z-frame", "z-sheet")).toBe("z-sheet");
    expect(cn("duration-in", "duration-panel")).toBe("duration-panel");
  });
});
