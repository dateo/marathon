import { useEffect, useRef, useState } from "react";
import { Copy, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { copyText } from "@/lib/clipboard";

// Copy and paste for the terminal where xterm offers neither: a phone has no
// Ctrl+V and no selection in the terminal's canvas. Over plain http the page
// may not read the clipboard, so Paste opens a text box the phone's own paste
// works in, and Copy shows the screen's text, where its own selection works.

// screenText: the lines the terminal shows, without trailing blank lines.
export function screenText(t) {
  const b = t.buffer.active;
  const top = b.viewportY ?? 0;
  const lines = [];
  for (let y = top; y < top + t.rows; y++) lines.push((b.getLine(y)?.translateToString(true) ?? "").trimEnd());
  while (lines.length && !lines[lines.length - 1]) lines.pop();
  return lines.join("\n");
}

// readClipboard: the clipboard's text where the page may read it, else null.
export async function readClipboard() {
  if (!window.isSecureContext || !navigator.clipboard?.readText) return null;
  try { return await navigator.clipboard.readText(); } catch { return null; }
}

// ClipSheet: mode "paste" sends what is typed or pasted into the box (onSend);
// mode "copy" shows text to select, or to copy whole.
export function ClipSheet({ mode, text, onSend, onClose }) {
  const [value, setValue] = useState("");
  const [copied, setCopied] = useState(false);
  const ref = useRef(null);
  useEffect(() => { ref.current?.focus({ preventScroll: true }); }, []);
  const paste = mode === "paste";
  const send = () => { if (value) onSend(value); onClose(); };
  return (
    <section role="dialog" aria-label={paste ? "Paste into the terminal" : "Copy from the terminal"}
      onKeyDown={(e) => { if (e.key === "Escape") { e.preventDefault(); onClose(); } }}
      className="absolute inset-x-0 bottom-0 z-40 flex max-h-[80%] flex-col gap-2 border-t border-white/15 bg-nav p-3 text-nav-fg shadow-lg">
      <div className="flex items-center gap-2">
        <h2 className="m-0 flex-1 text-label text-nav-active">{paste ? "Paste into the terminal" : "Copy from the terminal"}</h2>
        <Button size="icon" variant="ghost" className="text-nav-fg hover:bg-nav-hover hover:text-nav-active" aria-label="Close" onClick={onClose}><X /></Button>
      </div>
      <p className="m-0 text-caption text-nav-fg/70">
        {paste ? "Long-press the box and choose Paste, or type. Send gives it to the terminal as one paste."
          : "Select what you need, or copy it all. This is the screen; for older lines scroll in tmux first (^b [)."}
      </p>
      <textarea ref={ref} value={paste ? value : text} readOnly={!paste} onChange={(e) => setValue(e.target.value)}
        aria-label={paste ? "Text to paste" : "Text on the screen"} spellCheck={false} autoCapitalize="off" autoCorrect="off"
        rows={paste ? 4 : 12}
        className="min-h-0 w-full flex-1 resize-none rounded-md border border-white/15 bg-white/5 p-2 font-mono text-[12.5px] text-nav-active" />
      <div className="flex justify-end gap-2">
        {paste
          ? <Button size="sm" variant="primary" disabled={!value} onClick={send}>Send</Button>
          : <Button size="sm" onClick={async () => { if (await copyText(text)) { setCopied(true); setTimeout(() => setCopied(false), 1500); } }}>
              <Copy />{copied ? "Copied" : "Copy all"}
            </Button>}
      </div>
    </section>
  );
}
