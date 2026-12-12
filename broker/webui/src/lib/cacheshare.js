// Cache reads (#111): the share of a session's or agent's input that came
// from the prompt cache, which costs a tenth of fresh input. A session far
// below its agent's usual share keeps paying for its prompt again, often
// because something changed the start of its prompt (MCP servers, the managed
// instructions, skills) while it ran.

export const cacheShare = (t) => (t?.input > 0 ? t.cr / t.input : null);

// Below by this much (share points) counts as far below; a session needs
// this much input before its share says anything.
export const LOW_BY = 0.25;
export const LOW_MIN_INPUT = 200_000;

// lowCache: whether session s (with s.t and s.agent) caches far worse than
// its agent does over the same range (byAgent: agent → totals).
export function lowCache(s, byAgent) {
  const mine = cacheShare(s.t), usual = cacheShare(byAgent[s.agent]);
  return mine != null && usual != null && s.t.input >= LOW_MIN_INPUT && mine < usual - LOW_BY;
}
