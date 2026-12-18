import { clsx } from "clsx";
import { extendTailwindMerge } from "tailwind-merge";

// tailwind-merge must know the dateo theme's names (index.css), or it takes
// text-label for a colour and drops it next to text-fg, or merges z-sheet away.
const twMerge = extendTailwindMerge({
  extend: {
    theme: {
      spacing: ["control-h", "control-h-sm", "row-h", "row-h-compact", "row-h-touch", "target-min", "target-touch",
        "topbar-h", "bottomnav-h", "sidebar-w", "marker-w"],
    },
    classGroups: {
      "font-size": [{ text: ["page-title", "section", "object", "kpi", "body", "table", "label", "caption", "data"] }],
      z: [{ z: ["sticky", "frame", "topbar", "sheet", "overlay", "popover", "toast"] }],
      duration: [{ duration: ["in", "out", "press", "panel", "slide", "change"] }],
    },
  },
});

export function cn(...inputs) {
  return twMerge(clsx(inputs));
}
