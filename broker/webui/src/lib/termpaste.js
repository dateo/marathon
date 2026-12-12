// What may reach an agent's terminal from the clipboard, and when an agent may
// write the clipboard.
//
// A paste is bracketed (ESC[200~ … ESC[201~) so the shell does not run its
// lines, but xterm does not strip an ESC[201~ inside the text: such a paste
// ends early and the rest is typed, Enter included. Clipboard text can come
// from an agent (OSC 52), so every paste goes through sanitizePaste.

// sanitizePaste drops C0 controls but tab, newline and carriage return, DEL
// and C1 controls: every ESC, so nothing in the text can end the bracket.
export function sanitizePaste(text) {
  return String(text ?? "").replace(/[\x00-\x08\x0b\x0c\x0e-\x1f\x7f-\x9f]/g, "");
}

// pasteLines: how many lines a paste has; one trailing line break does not count.
export function pasteLines(text) {
  const lines = String(text ?? "").split(/\r\n|\r|\n/);
  if (lines.length > 1 && lines[lines.length - 1] === "") lines.pop();
  return lines.length;
}

// gestureGate: whether the user acted on the terminal (a key, a click, a
// touch) within the last windowMs. tmux's copy mode and Claude Code's copy
// follow a key or a mouse drag; an OSC 52 write without one comes from the
// agent alone and must not reach the clipboard.
export function gestureGate(windowMs = 2000, now = () => Date.now()) {
  let last = -Infinity;
  return {
    mark() { last = now(); },
    recent() { return now() - last <= windowMs; },
  };
}
