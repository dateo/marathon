// Copying text from the page. The Clipboard API only exists in secure
// contexts (https, localhost); the stack's web UI runs over plain http on the
// WireGuard address, so copying falls back to a hidden textarea and
// execCommand("copy"), which works right after a user action. Selecting the
// textarea takes the focus (the terminal's keys would land on the page), so the
// element that had it gets it back.
export async function copyText(text) {
  if (window.isSecureContext && navigator.clipboard?.writeText) {
    try { await navigator.clipboard.writeText(text); return true; } catch { /* fall back */ }
  }
  const had = document.activeElement;
  const ta = document.createElement("textarea");
  ta.value = text;
  ta.dataset.copy = "";
  ta.setAttribute("readonly", "");
  ta.style.position = "fixed";
  ta.style.opacity = "0";
  document.body.appendChild(ta);
  ta.select();
  try { return document.execCommand("copy"); } catch { return false; } finally {
    ta.remove();
    if (had && had !== document.body && had.isConnected) had.focus({ preventScroll: true });
  }
}
