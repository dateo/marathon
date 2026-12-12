// A team task's token budget (#108), as phei keeps it: budget, budgetUsed
// (what the broker last reported) and budgetState ("", warned, stopped).

// tokens: 8300 → "8.3k", 10000 → "10k", 1200000 → "1.2M", as phei writes them.
export function tokens(n) {
  const short = (v, unit) => `${Number(v.toFixed(v < 10 ? 1 : 0))}${unit}`;
  if (n >= 1e6) return short(n / 1e6, "M");
  if (n >= 1e3) return short(n / 1e3, "k");
  return String(n);
}

export const BUDGET_TONE = { warned: "warning", stopped: "danger" };

// budgetWords: "budget 8.3k of 10k (83 %)", "stopped at its budget of 10k".
export function budgetWords(t) {
  if (!(t?.budget > 0)) return "";
  if (t.budgetState === "stopped") return `stopped at its budget of ${tokens(t.budget)}`;
  const share = Math.floor((100 * (t.budgetUsed || 0)) / t.budget);
  return `budget ${tokens(t.budgetUsed || 0)} of ${tokens(t.budget)} (${share} %)`;
}
