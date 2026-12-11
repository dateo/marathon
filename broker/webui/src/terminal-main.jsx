import { StrictMode, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import "./index.css";
import { TerminalWithSwitcher } from "@/pages/Terminal";

// The terminal is its own page (/terminal.html): xterm.js draws with <style>
// elements, so only this page allows inline styles (the broker sends it a CSP
// with style-src 'unsafe-inline'; scripts stay 'self'). The rest of the web UI
// keeps the strict policy. The web UI frames it on #/terminal/<agent>
// (components/terminalframe.jsx): /terminal.html#agent=claude-1&pane=%253&back=…&embed=1.

function params() {
  const p = new URLSearchParams(location.hash.replace(/^#/, ""));
  return { agent: p.get("agent") || "", pane: p.get("pane") || "", back: p.get("back") || "/#/agents", mode: p.get("mode") === "login" ? "login" : "" };
}

function TerminalApp() {
  const [p] = useState(params);
  const [ok, setOk] = useState(null);
  useEffect(() => {
    const dark = matchMedia("(prefers-color-scheme: dark)").matches;
    document.documentElement.dataset.theme = dark ? "dark" : "light";
    fetch("/api/session", { credentials: "same-origin" }).then((r) => setOk(r.ok)).catch(() => setOk(false));
  }, []);
  useEffect(() => { document.title = `Terminal ${p.agent} · marathon`; }, [p.agent]);
  if (ok === false) { (window.top === window ? location : window.top.location).replace("/#/agents"); return null; } // signs in there
  if (ok === null) return null;
  if (!/^claude-\d+$/.test(p.agent)) {
    return <main className="grid h-dvh place-items-center bg-page p-6 text-table text-muted">No agent given. <a href="/#/agents" target="_top">Back to the agents</a></main>;
  }
  return <TerminalWithSwitcher />; // the agent and pane can change in place (session switcher)
}

createRoot(document.getElementById("root")).render(<StrictMode><TerminalApp /></StrictMode>);
