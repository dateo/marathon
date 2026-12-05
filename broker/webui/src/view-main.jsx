import { StrictMode, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import "./index.css";
import { Viewer } from "@/pages/Viewer";

// The file viewer is its own page (/view.html): same origin as the broker, so
// the session cookie goes along. Link: /view.html?agent=claude-1&path=/abs/file#L12,
// and list=1 lists a folder without asking first.

function params() {
  const q = new URLSearchParams(location.search);
  const m = /^#L(\d+)$/.exec(location.hash);
  return { agent: q.get("agent") || "", path: q.get("path") || "", line: m ? Number(m[1]) : 0, list: q.get("list") === "1" };
}

const signIn = () => location.replace("/#/agents"); // signs in there

// Same set as the broker's stackAgentRe.
export const validTarget = (agent, path) => /^claude-(local-)?\d+$/.test(agent) && path.startsWith("/");

function ViewApp() {
  const [p] = useState(params);
  const [ok, setOk] = useState(null);
  useEffect(() => {
    const dark = matchMedia("(prefers-color-scheme: dark)").matches;
    document.documentElement.dataset.theme = dark ? "dark" : "light";
    fetch("/api/session", { credentials: "same-origin" }).then((r) => setOk(r.ok)).catch(() => setOk(false));
  }, []);
  useEffect(() => { document.title = `${p.agent} ${p.path} · marathon`; }, [p.agent, p.path]);
  if (ok === false) { signIn(); return null; }
  if (ok === null) return null;
  if (!validTarget(p.agent, p.path)) {
    return <main className="grid h-dvh place-items-center bg-page p-6 text-table text-muted">No agent or absolute path given. <a href="/#/agents">Back to the agents</a></main>;
  }
  return <Viewer agent={p.agent} path={p.path} line={p.line} list={p.list} onSignedOut={signIn} />;
}

const root = document.getElementById("root");
if (root) createRoot(root).render(<StrictMode><ViewApp /></StrictMode>);
