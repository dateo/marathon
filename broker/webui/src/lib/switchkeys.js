// The session switcher's keys as a small state machine, shared by the
// terminal (called from xterm's custom key handler, before the shell sees the
// key) and the main app (window listener). handle(e) returns true when the
// key belongs to the switcher; the caller then keeps it from anyone else.
//
//   Alt+`         open the recently-used list on its 2nd entry, then move on;
//   Shift+Alt+`   move back; releasing Alt switches; Escape cancels
//   Alt+K         search overlay
//   Alt+↑ / Alt+↓ previous / next session
//
// Keys are matched by e.code, so keyboard layouts do not matter.

export function createSwitchKeys(actions, count) {
  let cycling = false;
  let index = 0;
  const cancel = () => { if (cycling) { cycling = false; actions.cycleCancel(); } };

  function handle(e) {
    if (e.type === "keyup") {
      if (cycling && e.key === "Alt") {
        cycling = false;
        actions.cycleCommit(index);
        return true;
      }
      return false;
    }
    if (e.type !== "keydown") return cycling && e.altKey && e.code === "Backquote"; // keypress of a consumed key
    if (cycling && e.key === "Escape") { cancel(); return true; }
    if (!e.altKey || e.ctrlKey || e.metaKey) return false;
    switch (e.code) {
      case "Backquote": {
        const n = count();
        if (n < 2) return true;
        if (!cycling) {
          cycling = true;
          index = e.shiftKey ? n - 1 : 1;
          const start = actions.cycleOpen(index); // may move the start, e.g. with no current session
          if (Number.isInteger(start)) index = start;
        } else {
          index = (index + (e.shiftKey ? -1 : 1) + n) % n;
          actions.cycleMove(index);
        }
        return true;
      }
      case "KeyK": cancel(); actions.search(); return true;
      case "ArrowDown": actions.step(1); return true;
      case "ArrowUp": actions.step(-1); return true;
    }
    return false;
  }

  return { handle, blur: cancel, state: () => ({ cycling, index }) };
}
