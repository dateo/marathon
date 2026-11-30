import { useEffect, useRef } from "react";
import "boopface/lite";

// An agent session's face (BoopFace, flat 2D by default; its view property is
// read-only, so it is not passed): a head in the agent's colour (grey until the
// theme's colour is known), BoopFace's own eyes, and an expression for what the session is doing. Loops (working,
// background) run until the mood changes; the others play once.
export const EXPRESSION = {
  working: "think", background: "waiting-wave", waiting: "wary", interrupted: "failure",
  finished: "success", sleeping: "sleep", new: "wake", idle: "idle",
};

const LOOPS = { working: undefined, background: { variant: "wave" } };

function bodyColor() {
  return getComputedStyle(document.documentElement).getPropertyValue("--fg-muted").trim() || "#6b7280";
}

export function AgentFace({ mood, color, size = 64 }) {
  const ref = useRef(null);
  useEffect(() => {
    const el = ref.current;
    if (!el?.play) return undefined;
    if (mood in LOOPS) {
      el.startWaiting(LOOPS[mood]);
      return () => el.stopWaiting();
    }
    if (mood === "sleeping") el.sleep();
    else el.play(EXPRESSION[mood] || "idle");
    return undefined;
  }, [mood]);
  const reduce = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
  return (
    <boop-face ref={ref} size={String(size)} color={color || bodyColor()} auto-sleep="0"
      motion={reduce ? "reduce" : "auto"} aria-hidden="true" />
  );
}
