// The artifact library (broker/artifacts.go): marathon's copy of the
// claude.ai artifacts the agents of every account published, edited or read.

// copyState: how far the local copy is from the artifact on claude.ai.
//   none      marathon knows the title and link, but has no page
//   stale     an edit or a file could not be applied: the page may be wrong
//   outdated  claude.ai has a newer version than the copy
//   current   the copy is the latest version marathon heard of
export function copyState(a) {
  if (!a?.files?.length) return "none";
  if (a.stale) return "stale";
  if (a.version && a.contentVersion && a.version !== a.contentVersion) return "outdated";
  return "current";
}

export const COPY_STATE = {
  none: { tone: "neutral", word: "link only", hint: "marathon has seen this artifact listed but not its page: an agent of its account can read it" },
  stale: { tone: "warning", word: "may be incomplete", hint: "a change could not be applied to the copy: read the artifact again in its account" },
  outdated: { tone: "warning", word: "outdated", hint: "claude.ai has a newer version than this copy" },
  current: { tone: "success", word: "current", hint: "the latest version marathon heard of" },
};

// filterArtifacts keeps those whose title, slug, account or agent contains
// every word of q.
export function filterArtifacts(list, q) {
  const words = String(q || "").toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return list || [];
  return (list || []).filter((a) => {
    const hay = [a.title, a.slug, a.account, a.agent].join(" ").toLowerCase();
    return words.every((w) => hay.includes(w));
  });
}

// accounts: the accounts the library holds artifacts of, with their counts,
// most first.
export function accounts(list) {
  const n = new Map();
  for (const a of list || []) n.set(a.account || "unknown account", (n.get(a.account || "unknown account") || 0) + 1);
  return [...n].sort((x, y) => y[1] - x[1] || x[0].localeCompare(y[0])).map(([account, count]) => ({ account, count }));
}

export const ACTION_WORD = { published: "published", edited: "edited", read: "read", listed: "listed" };

export function bytes(n) {
  if (!n) return "0 B";
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(n < 10240 ? 1 : 0)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}
