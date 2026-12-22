import { useEffect, useMemo, useRef, useState } from "react";
import { ChevronLeft, ChevronRight, CircleDot, Container, File, Folder, GitMerge, GitPullRequest, Globe, Images, Maximize2, MonitorPlay, MousePointerClick, PanelRightClose, PanelRightOpen, Plug, Server, Sparkles, SquareCheck, X } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Tip } from "@/components/ui/tooltip";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { imageURL, Lightbox } from "@/components/chatmedia";
import { DiagramViewer } from "@/components/mermaid";
import { JoinScreen } from "@/components/joinscreen";
import { PANE_WIDTH, clampWidth, setPaneWidth, storedWidth } from "@/components/resize";
import { fileTree, sessionMedia } from "@/lib/sessionmedia";
import { viewerHref } from "@/lib/agentlinks";
import { absFmt, rel } from "@/lib/format";
import { api } from "@/lib/api";

// The pane beside a conversation (below it on a phone): the session's browser
// and VMs live, and what the session worked with. Browser: the broker takes a
// picture of the session's own browser every 1.5 s while you watch (broker
// live.go); without one it shows the screenshots the session took. VM: the
// screen and the serial console from qemu-mcp. Docker: the agent's containers
// and their logs from docker-gate. Session: pictures, files, pages, VMs,
// skills and MCP servers from the conversation.

const PICTURE_EVERY = 1500;

// useVisible: whether the page is in front, so hidden tabs do not poll.
function useVisible() {
  const [v, setV] = useState(typeof document === "undefined" || document.visibilityState !== "hidden");
  useEffect(() => {
    const on = () => setV(document.visibilityState !== "hidden");
    document.addEventListener("visibilitychange", on);
    return () => document.removeEventListener("visibilitychange", on);
  }, []);
  return v;
}

// LivePicture: url's picture, fetched again every `every` ms after the last one
// arrived; the old one stays until the new one is there, so it does not flicker.
// join ({vm} or {agent, session}): the screen can be joined, from the caption
// or from full screen, to take part with mouse and keyboard (JoinScreen).
export function LivePicture({ url, every = PICTURE_EVERY, alt, onFail, className = "", join = null }) {
  const [src, setSrc] = useState("");
  const [full, setFull] = useState(false);
  const [joined, setJoined] = useState(false);
  const [at, setAt] = useState(0);
  const visible = useVisible();
  const fail = useRef(onFail);
  fail.current = onFail;
  useEffect(() => {
    if (!url || !visible || joined) return undefined;
    let stop = false, t = null;
    const next = () => {
      if (stop) return;
      const img = new Image();
      const u = `${url}${url.includes("?") ? "&" : "?"}t=${Date.now()}`;
      img.onload = () => { if (stop) return; setSrc(u); setAt(Date.now()); t = setTimeout(next, every); };
      img.onerror = () => { if (stop) return; fail.current?.(); t = setTimeout(next, every * 3); };
      img.src = u;
    };
    next();
    return () => { stop = true; clearTimeout(t); };
  }, [url, every, visible, joined]);
  const startJoin = () => { setFull(false); setJoined(true); };
  const joinButton = (cls) => join && (
    <button type="button" onClick={startJoin} className={cls}>
      <MousePointerClick className="size-3.5" aria-hidden />Join
    </button>
  );
  if (!src) return <p className="m-0 p-4 text-caption text-muted">Loading the picture…</p>;
  return (
    <figure className={`m-0 flex flex-col gap-1 ${className}`}>
      <button type="button" onClick={() => setFull(true)} title="Open full screen to zoom" className="block cursor-zoom-in rounded-sm p-0">
        <img src={src} alt={alt} className="w-full rounded-sm border border-line bg-subtle object-contain" />
      </button>
      <figcaption className="flex items-center gap-2 text-caption text-faint">
        <span className="flex-1">Live · {absFmt.format(new Date(at))}</span>
        {joinButton("inline-flex items-center gap-1 rounded-sm px-1 text-muted hover:text-fg")}
        <button type="button" onClick={() => setFull(true)} className="inline-flex items-center gap-1 rounded-sm px-1 text-muted hover:text-fg">
          <Maximize2 className="size-3.5" aria-hidden />Full screen
        </button>
      </figcaption>
      <DiagramViewer src={full ? src : null} label={alt} onClose={() => setFull(false)}
        actions={join && <Tip label="Take part with your mouse and keyboard"><Button size="sm" variant="primary" onClick={startJoin}><MousePointerClick />Join</Button></Tip>} />
      <JoinScreen target={joined ? join : null} label={alt} onLeave={() => setJoined(false)} />
    </figure>
  );
}

function BrowserTab({ agent, session, media, live }) {
  const [info, setInfo] = useState(null);
  const visible = useVisible();
  useEffect(() => {
    if (!live || !visible) { setInfo(null); return undefined; }
    let stop = false;
    const load = () => api(`/api/live/browser?${new URLSearchParams({ agent, session, info: "1" })}`)
      .then((d) => !stop && setInfo(d)).catch(() => !stop && setInfo({ live: false }));
    load();
    const t = setInterval(load, 5000);
    return () => { stop = true; clearInterval(t); };
  }, [agent, session, live, visible]);
  const shots = media.shots;
  const [pick, setPick] = useState(-1); // -1: the newest
  const i = pick < 0 ? shots.length - 1 : pick;
  const shot = shots[i];
  const page = shot?.page || media.pages[media.pages.length - 1];
  const [big, setBig] = useState(null);
  return (
    <div className="flex flex-col gap-3">
      {info?.live && (
        <section aria-label="Browser, live" className="flex flex-col gap-1">
          <h3 className="m-0 flex items-center gap-2 text-table font-semibold">
            <span className="size-2 rounded-full bg-success" aria-hidden />
            {info.backend === "playwright" ? "Playwright" : "Chrome DevTools"}, live
          </h3>
          <LivePicture url={`/api/live/browser?${new URLSearchParams({ agent, session })}`} alt="The session's browser, live" join={{ agent, session }} />
        </section>
      )}
      {!info?.live && (
        <p className="m-0 text-caption text-muted">
          {live ? "No open browser the broker can see. While the session uses Playwright or Chrome DevTools, its browser shows here live." : "The session has ended."}
          {shots.length > 0 && " Below: the screenshots it took."}
        </p>
      )}
      {page?.url && <p className="m-0 break-all text-data text-faint" translate="no">{page.title ? `${page.title} · ` : ""}{page.url}</p>}
      {shots.length > 0 && (
        <section aria-label="Screenshots of the session" className="flex flex-col gap-1">
          <div className="flex items-center gap-2">
            <h3 className="m-0 flex-1 text-table font-semibold">Screenshots</h3>
            <Button size="icon" variant="ghost" aria-label="Earlier screenshot" disabled={i <= 0} onClick={() => setPick(Math.max(0, i - 1))}><ChevronLeft /></Button>
            <span className="text-caption tabular-nums text-muted">{i + 1} / {shots.length}</span>
            <Button size="icon" variant="ghost" aria-label="Later screenshot" disabled={i >= shots.length - 1} onClick={() => setPick(i + 1 >= shots.length - 1 ? -1 : i + 1)}><ChevronRight /></Button>
          </div>
          <button type="button" className="rounded-sm border border-line bg-subtle p-0" onClick={() => setBig(imageURL(agent, session, shot.ref))} aria-label={`Show large: ${shot.caption}`}>
            <img src={imageURL(agent, session, shot.ref)} alt="" className="w-full object-contain" />
          </button>
          <p className="m-0 text-caption text-faint">{shot.caption}{shot.ts ? ` · ${rel(new Date(shot.ts))} ago` : ""}</p>
        </section>
      )}
      <Lightbox src={big} alt="Screenshot" caption={shot?.caption} onClose={() => setBig(null)} />
    </div>
  );
}

function VMTab({ media }) {
  const [vms, setVMs] = useState(null);
  const [error, setError] = useState("");
  const visible = useVisible();
  useEffect(() => {
    if (!visible) return undefined;
    let stop = false;
    const load = () => api("/api/live/vm/vms").then((d) => { if (!stop) { setVMs(d.vms || []); setError(""); } })
      .catch((e) => !stop && setError(e.message));
    load();
    const t = setInterval(load, 5000);
    return () => { stop = true; clearInterval(t); };
  }, [visible]);
  const mine = new Set(media.vms.map((v) => v.name));
  const running = (vms || []).filter((v) => v.running);
  const list = [...running.filter((v) => mine.has(v.name)), ...running.filter((v) => !mine.has(v.name))];
  const [name, setName] = useState("");
  const shown = list.find((v) => v.name === name) || list[0];
  if (error) return <p className="m-0 text-caption text-danger">{error}</p>;
  if (!vms) return <p className="m-0 text-caption text-muted">Asking qemu-mcp…</p>;
  if (!shown) return <p className="m-0 text-caption text-muted">No VM runs. When the session starts one with qemu-mcp, its screen and console show here live.</p>;
  return (
    <div className="flex flex-col gap-3">
      {list.length > 1 && (
        <div className="flex flex-wrap gap-1.5" role="group" aria-label="VMs">
          {list.map((v) => (
            <Button key={v.name} size="sm" variant={v.name === shown.name ? "primary" : "default"} onClick={() => setName(v.name)}>
              {v.name}{!mine.has(v.name) && <span className="text-caption opacity-70"> (other session)</span>}
            </Button>
          ))}
        </div>
      )}
      <LivePicture url={`/api/live/vm/screen?${new URLSearchParams({ name: shown.name })}`} every={2000} alt={`Screen of the VM ${shown.name}, live`} join={{ vm: shown.name }} />
      <VMConsole name={shown.name} />
    </div>
  );
}

function VMConsole({ name }) {
  const [text, setText] = useState("");
  const visible = useVisible();
  const box = useRef(null);
  useEffect(() => {
    if (!visible) return undefined;
    let stop = false;
    const load = () => api(`/api/live/vm/console?${new URLSearchParams({ name, bytes: "8192" })}`).then((d) => !stop && setText(d.text || "")).catch(() => {});
    load();
    const t = setInterval(load, 2000);
    return () => { stop = true; clearInterval(t); };
  }, [name, visible]);
  useEffect(() => { const el = box.current; if (el) el.scrollTop = el.scrollHeight; }, [text]);
  return (
    <section aria-label={`Serial console of ${name}`} className="flex flex-col gap-1">
      <h3 className="m-0 text-table font-semibold">Serial console</h3>
      <pre ref={box} className="m-0 max-h-64 overflow-auto rounded-sm bg-nav p-2 text-data text-nav-fg" translate="no">{text || "(nothing yet)"}</pre>
    </section>
  );
}

// stateTone: a container's state as a badge colour.
const stateTone = (state) => (state === "running" ? "success" : state === "restarting" || state === "paused" ? "warning" : "neutral");

function DockerTab({ agent, media }) {
  const [all, setAll] = useState(false);
  const [list, setList] = useState(null);
  const [error, setError] = useState("");
  const visible = useVisible();
  useEffect(() => {
    if (!visible) return undefined;
    let stop = false;
    const q = all ? "" : `?${new URLSearchParams({ agent })}`;
    const load = () => api(`/api/live/docker/containers${q}`).then((d) => { if (!stop) { setList(d.containers || []); setError(""); } })
      .catch((e) => !stop && setError(e.message));
    load();
    const t = setInterval(load, 5000);
    return () => { stop = true; clearInterval(t); };
  }, [agent, all, visible]);
  const [id, setId] = useState("");
  const shown = (list || []).find((c) => c.id === id) || (list || [])[0];
  const head = (
    <label className="flex items-center gap-2 text-caption text-muted pointer-coarse:min-h-target-touch">
      <input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} className="size-4" />
      All agents' containers
    </label>
  );
  // "Docker for the agents is off" is a setting, not a failure.
  if (error) return <p className={`m-0 text-caption ${/ is off/.test(error) ? "text-muted" : "text-danger"}`}>{error}</p>;
  if (!list) return <p className="m-0 text-caption text-muted">Asking docker-gate…</p>;
  return (
    <div className="flex flex-col gap-3">
      {head}
      {!shown && (
        <p className="m-0 text-caption text-muted">
          {all ? "No agent has created a container." : `${agent} has no containers.`} When it runs one through Docker, it shows here live with its log.
          {media.docker.length > 0 && ` This session ran ${media.docker.length} docker command${media.docker.length === 1 ? "" : "s"}.`}
        </p>
      )}
      {shown && (
        <ul className="m-0 flex list-none flex-col gap-1 p-0" aria-label="Containers">
          {list.map((c) => (
            <li key={c.id}>
              <button type="button" onClick={() => setId(c.id)} aria-pressed={c.id === shown.id}
                className={`flex w-full flex-col gap-0.5 rounded-md border px-2.5 py-1.5 text-left pointer-coarse:min-h-target-touch ${c.id === shown.id ? "border-brand bg-brand-soft" : "border-line hover:bg-hover"}`}>
                <span className="flex items-center gap-2">
                  <span className="min-w-0 flex-1 truncate text-table font-semibold" translate="no">{c.name || c.id.slice(0, 12)}</span>
                  <Badge tone={stateTone(c.state)}>{c.state}</Badge>
                </span>
                <span className="truncate text-caption text-muted" translate="no">
                  {c.image}{all && c.agent ? ` · ${c.agent}` : ""}{c.ports?.length ? ` · ${c.ports.join(", ")}` : ""}
                </span>
                <span className="text-caption text-faint">{c.status}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
      {shown && <DockerLogs id={shown.id} name={shown.name || shown.id.slice(0, 12)} running={shown.state === "running"} />}
    </div>
  );
}

function DockerLogs({ id, name, running }) {
  const [text, setText] = useState(null);
  const [error, setError] = useState("");
  const visible = useVisible();
  const box = useRef(null);
  useEffect(() => {
    if (!visible) return undefined;
    let stop = false;
    const load = () => api(`/api/live/docker/logs?${new URLSearchParams({ id, lines: "300" })}`)
      .then((d) => { if (!stop) { setText(d.text || ""); setError(""); } }).catch((e) => !stop && setError(e.message));
    load();
    const t = running ? setInterval(load, 2000) : null;
    return () => { stop = true; clearInterval(t); };
  }, [id, running, visible]);
  useEffect(() => { const el = box.current; if (el) el.scrollTop = el.scrollHeight; }, [text]);
  return (
    <section aria-label={`Log of ${name}`} className="flex flex-col gap-1">
      <h3 className="m-0 flex items-center gap-2 text-table font-semibold">
        {running && <span className="size-2 rounded-full bg-success" aria-hidden />}
        Log{running ? ", live" : ""}
      </h3>
      {error && <p className="m-0 text-caption text-danger">{error}</p>}
      <pre ref={box} className="m-0 max-h-96 overflow-auto rounded-sm bg-nav p-2 text-data text-nav-fg whitespace-pre-wrap break-all" translate="no">{text === null ? "Loading…" : text || "(no output yet)"}</pre>
    </section>
  );
}

// absPath: a file of the session as an absolute path (Claude's tools give one;
// a relative one is taken from the session's folder).
export const absPath = (p, cwd) => (p.startsWith("/") || !cwd ? p : `${cwd.replace(/\/+$/, "")}/${p.replace(/^\.\//, "")}`);

// publicURL: a page the user's browser can open too (not the agent's own
// localhost or a stack-internal host name).
export const publicURL = (u) => {
  try {
    const { protocol, hostname } = new URL(u);
    return /^https?:$/.test(protocol) && hostname.includes(".") && !/^(127\.|0\.0\.0\.0$|\[?::1)/.test(hostname);
  } catch { return false; }
};

function TreeNode({ node, depth = 0, agent, cwd }) {
  if (node.children) {
    return (
      <li>
        <details open={depth < 2}>
          <summary className="flex cursor-pointer items-center gap-1.5 py-0.5 text-table">
            <Folder className="size-3.5 shrink-0 text-faint" aria-hidden /><span className="truncate" translate="no">{node.name}</span>
          </summary>
          <ul className="m-0 list-none border-l border-line pl-3">{node.children.map((c) => <TreeNode key={c.path} node={c} depth={depth + 1} agent={agent} cwd={cwd} />)}</ul>
        </details>
      </li>
    );
  }
  const f = node.file;
  const path = absPath(f.path, cwd);
  return (
    <li className="flex items-center gap-1.5 py-0.5 text-table">
      <File className="size-3.5 shrink-0 text-faint" aria-hidden />
      {path.startsWith("/")
        ? <a href={viewerHref(agent, path)} target="_blank" rel="noopener noreferrer" aria-label={`Open ${node.name}`}
            className="min-w-0 flex-1 truncate text-brand underline decoration-brand/40 underline-offset-2 hover:decoration-brand" translate="no">{node.name}</a>
        : <span className="min-w-0 flex-1 truncate" translate="no">{node.name}</span>}
      {f.ops.map((op) => <Badge key={op} tone={op === "read" ? "neutral" : "info"}>{op}</Badge>)}
    </li>
  );
}

const WORK_KIND = {
  pr: ["Pull request", GitPullRequest], mr: ["Merge request", GitPullRequest],
  issue: ["Issue", CircleDot], "work item": ["Work item", SquareCheck],
};
const WORK_ACTION_TONE = { created: "success", merged: "success", commented: "info", updated: "info", linked: "neutral" };

// workItemURL: the item's link; GitHub's can be built from what the MCP call named.
export function workItemURL(w) {
  if (w.url) return w.url;
  if (w.host === "github.com") return `https://github.com/${w.project}/${w.kind === "pr" ? "pull" : "issues"}/${w.number}`;
  return "";
}

function WorkItem({ item: w }) {
  const [label, Icon] = WORK_KIND[w.kind] || WORK_KIND.issue;
  const url = workItemURL(w);
  const ref = w.key || `${w.project}${w.kind === "mr" ? "!" : "#"}${w.number}`;
  const merged = w.actions.includes("merged");
  const name = (
    <>
      <span className="font-medium" translate="no">{ref}</span>
      {w.title && <span className="text-muted"> · {w.title}</span>}
    </>
  );
  // "viewed" is the default and "linked" is said by "from you": neither gets a badge.
  const badges = w.actions.filter((a) => a !== "viewed" && a !== "linked");
  return (
    <li className="flex items-center gap-2 text-table">
      {merged ? <GitMerge className="size-4 shrink-0 text-faint" aria-hidden /> : <Icon className="size-4 shrink-0 text-faint" aria-hidden />}
      <span className="sr-only">{label} </span>
      <span className="min-w-0 flex-1 break-words">
        {url ? <a href={url} target="_blank" rel="noopener noreferrer" className="text-brand underline decoration-brand/40 underline-offset-2 hover:decoration-brand">{name}</a> : name}
      </span>
      {badges.map((a) => <Badge key={a} tone={WORK_ACTION_TONE[a]}>{a}</Badge>)}
      {w.by.includes("you") && <Badge tone="neutral">from you</Badge>}
    </li>
  );
}

function SessionTab({ agent, session, media, cwd }) {
  const tree = useMemo(() => fileTree(media.files, cwd), [media.files, cwd]);
  const [big, setBig] = useState(null);
  // A group with nothing in it is only named in one line at the end, so what
  // the session did is not pushed down by empty boxes. The groups are called
  // in order as the children below, before that line.
  const empty = [];
  const group = (title, Icon, n, children) => {
    if (!children) { empty.push(title); return null; }
    return (
      <details open className="rounded-md border border-line">
        <summary className="flex cursor-pointer items-center gap-2 px-3 py-2 text-table font-semibold">
          <Icon className="size-4 text-faint" aria-hidden /><span className="flex-1">{title}</span><span className="text-caption tabular-nums text-faint">{n}</span>
        </summary>
        <div className="border-t border-line px-3 py-2">{children}</div>
      </details>
    );
  };
  return (
    <div className="flex flex-col gap-2">
      {group("Pictures", Images, media.pictures.length, media.pictures.length === 0 ? null : (
        <ul className="m-0 grid list-none grid-cols-3 gap-1.5 p-0">
          {media.pictures.map((p) => (
            <li key={p.ref}>
              <Tip label={p.caption}><button type="button" className="block w-full overflow-hidden rounded-sm border border-line bg-subtle p-0"
                aria-label={`Show large: ${p.caption}`} onClick={() => setBig(p)}>
                <img src={imageURL(agent, session, p.ref)} alt="" loading="lazy" className="aspect-[4/3] w-full object-cover object-top" />
              </button></Tip>
            </li>
          ))}
        </ul>
      ))}
      {group("Files", Folder, media.files.length, tree.length === 0 ? null : (
        <ul className="m-0 list-none p-0">{tree.map((n) => <TreeNode key={n.path} node={n} agent={agent} cwd={cwd} />)}</ul>
      ))}
      {group("Pages", Globe, media.pages.length, media.pages.length === 0 ? null : (
        <ul className="m-0 flex list-none flex-col gap-1 p-0">
          {media.pages.map((p, i) => (
            <li key={`${p.url}-${i}`} className="break-all text-data" translate="no">
              {publicURL(p.url)
                ? <a href={p.url} target="_blank" rel="noopener noreferrer" className="text-brand underline decoration-brand/40 underline-offset-2 hover:decoration-brand">{p.title ? `${p.title} · ` : ""}{p.url}</a>
                : <>{p.title ? `${p.title} · ` : ""}{p.url}</>}
            </li>
          ))}
        </ul>
      ))}
      {group("VMs", Server, media.vms.length, media.vms.length === 0 ? null : (
        <ul className="m-0 flex list-none flex-col gap-1 p-0">
          {media.vms.map((v) => <li key={v.name} className="flex items-center gap-2 text-table"><span translate="no">{v.name}</span>{v.ended ? <Badge tone="neutral">stopped</Badge> : <Badge tone="success">started</Badge>}</li>)}
        </ul>
      ))}
      {group("Issues and merge requests", GitPullRequest, media.work.length, media.work.length === 0 ? null : (
        <ul className="m-0 flex list-none flex-col gap-1.5 p-0">
          {media.work.map((w) => <WorkItem key={`${w.kind}|${w.project}|${w.number}`} item={w} />)}
        </ul>
      ))}
      {group("Skills", Sparkles, media.skills.length, media.skills.length === 0 && media.available.length === 0 ? null : (
        <div className="flex flex-col gap-2">
          {media.skills.length === 0 ? <p className="m-0 text-caption text-muted">None used yet.</p> : (
            <ul className="m-0 flex list-none flex-col gap-1 p-0">
              {media.skills.map((k) => (
                <li key={k.name} className="flex items-center gap-2 text-table">
                  <span className="min-w-0 flex-1 break-words" translate="no">{k.name}</span>
                  {k.by.includes("you") && <Badge tone="info">by you</Badge>}
                  <span className="text-caption tabular-nums text-faint">{k.uses}×</span>
                </li>
              ))}
            </ul>
          )}
          {media.available.length > 0 && (
            <details>
              <summary className="cursor-pointer text-caption text-muted hover:text-fg">{media.available.length} available to the session</summary>
              <ul className="m-0 mt-1 flex list-none flex-wrap gap-1 p-0" aria-label="Skills the session can use">
                {media.available.map((n) => <li key={n} className="rounded-sm bg-sunken px-1.5 text-data" translate="no">{n}</li>)}
              </ul>
            </details>
          )}
        </div>
      ))}
      {group("MCP servers", Plug, media.mcps.length, media.mcps.length === 0 ? null : (
        <ul className="m-0 flex list-none flex-col gap-2 p-0">
          {media.mcps.map((m) => (
            <li key={m.server} className="flex flex-col gap-0.5">
              <div className="flex items-center gap-2 text-table">
                <span className="min-w-0 flex-1 break-words font-medium" translate="no">{m.server}</span>
                {m.errors > 0 && <Badge tone="danger">{m.errors} failed</Badge>}
                <span className="text-caption tabular-nums text-faint">{m.calls} {m.calls === 1 ? "call" : "calls"}</span>
              </div>
              <p className="m-0 text-caption text-muted" translate="no">{m.tools.map((t) => (t.calls > 1 ? `${t.name} ${t.calls}×` : t.name)).join(" · ")}</p>
            </li>
          ))}
        </ul>
      ))}
      {empty.length > 0 && <p className="m-0 px-1 text-caption text-faint">Nothing yet: {empty.join(", ")}.</p>}
      <Lightbox src={big ? imageURL(agent, session, big.ref) : null} alt={big?.caption || "Picture"} caption={big ? `${big.caption}${big.ts ? ` · ${absFmt.format(new Date(big.ts))}` : ""}` : ""} onClose={() => setBig(null)} />
    </div>
  );
}

// livePaneTab: which tab to open first: a running VM, Docker or the browser of
// the session before its tree.
export function livePaneTab(media) {
  if (media.vms.some((v) => !v.ended)) return "vm";
  if (media.docker?.length) return "docker";
  if (media.shots.length || media.pages.length) return "browser";
  return "session";
}

// wideWidth: the pane wide, for a VM's or browser's screen: 70% of the room
// beside the side navigation, leaving the conversation at least 320px.
export function wideWidth(room) {
  return Math.round(Math.min(room * 0.7, room - 320));
}
const room = () => document.getElementById("main")?.parentElement?.clientWidth || window.innerWidth;

// WidthToggle: the pane wide, or back at its default width.
function WidthToggle() {
  const isWide = () => storedWidth(PANE_WIDTH.storageKey) >= clampWidth(wideWidth(room()), window.innerWidth) - 1;
  const [wide, setWide] = useState(isWide);
  const toggle = () => {
    const next = !isWide();
    setPaneWidth(PANE_WIDTH.cssVar, PANE_WIDTH.storageKey, next ? wideWidth(room()) : 0);
    setWide(next);
  };
  const label = wide ? "Default width" : "Wider";
  return (
    <Tip label={label}><Button variant="ghost" size="icon" aria-label={label} aria-pressed={wide} className="max-lg:hidden" onClick={toggle}>
      {wide ? <PanelRightClose /> : <PanelRightOpen />}
    </Button></Tip>
  );
}

export function LivePane({ agent, session, entries, live, cwd, onClose }) {
  const media = useMemo(() => sessionMedia(entries), [entries]);
  // Until you pick a tab, it follows what the session did: the conversation
  // loads after the pane opens.
  const [picked, setTab] = useState("");
  const tab = picked || livePaneTab(media);
  const tabs = [["browser", "Browser", MonitorPlay], ["vm", "VM", Server], ["docker", "Docker", Container], ["session", "Session", Images]];
  return (
    <Tabs value={tab} onValueChange={setTab} asChild className="h-full min-h-0 gap-0 bg-surface">
    <aside aria-labelledby="livepane-title">
      <h2 id="livepane-title" className="sr-only">Live view and session</h2>
      <div className="flex items-center gap-2 border-b border-line pl-3 pr-1.5">
        <TabsList aria-label="View" className="flex-1 shadow-none">
          {tabs.map(([id, label, Icon]) => (
            <TabsTrigger key={id} value={id}><Icon aria-hidden />{label}</TabsTrigger>
          ))}
        </TabsList>
        <WidthToggle />
        <Tip label="Close the live view"><Button variant="ghost" size="icon" aria-label="Close the live view" onClick={onClose}><X /></Button></Tip>
      </div>
      <TabsContent value={tab} className="min-h-0 flex-1 overflow-y-auto p-3">
        {tab === "browser" && <BrowserTab agent={agent} session={session} media={media} live={live} />}
        {tab === "vm" && <VMTab media={media} />}
        {tab === "docker" && <DockerTab agent={agent} media={media} />}
        {tab === "session" && <SessionTab agent={agent} session={session} media={media} cwd={cwd} />}
      </TabsContent>
    </aside>
    </Tabs>
  );
}
