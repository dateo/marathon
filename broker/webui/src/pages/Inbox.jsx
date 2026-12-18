import { Inbox as InboxIcon, TriangleAlert } from "lucide-react";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { DataTable } from "@/components/ui/table";
import { AgentChip, KindBadge, EmptyState, useTick } from "@/components/common";
import { useConnected } from "@/lib/connection";
import { absFmt, rel, shortPath, timeFmt } from "@/lib/format";

export function InboxPage({ items, updated, openId, panelOpen }) {
  useTick(30000);
  const connected = useConnected();
  // The Session column needs room: from 1024 px, and not beside an open flyout.
  const col = panelOpen ? "hidden" : "max-lg:hidden";
  const under = panelOpen ? "" : "lg:hidden";
  // The whole row (on a phone, the card) opens the request; its name is the link.
  const columns = [
    { key: "kind", header: "Kind", card: "status", cell: (it) => <KindBadge kind={it.kind} background={it.background} open={it.openItems?.length} /> },
    { key: "agent", header: "Agent", cardLabel: false, cell: (it) => <AgentChip agent={it.agent} /> },
    { key: "request", header: "Request", card: "title", className: "w-full max-w-0", cell: (it) => <>
      <a href={`#/inbox/r/${it.id}`} data-row-link aria-current={it.id === openId ? "true" : undefined}
        className="block truncate font-medium text-fg no-underline hover:text-brand hover:underline">{it.summary || "Request"}</a>
      {it.sessionTitle && <span data-session-under className={`block truncate text-caption font-normal text-muted ${under}`}>{it.sessionTitle}</span>}
      <span className="block truncate text-data font-normal text-faint" translate="no">{shortPath(it.cwd)}</span>
      {it.status === "sending" && <span className="text-caption font-normal text-faint">Sending…</span>}
      {it.status === "failed" && <span className="text-caption font-normal text-danger">Not sent</span>}
    </> },
    { key: "session", header: "Session", card: "hide", headClassName: col, className: `max-w-[16rem] truncate text-muted ${col}`,
      cell: (it) => <span data-session title={it.sessionTitle || undefined}>{it.sessionTitle || "–"}</span> },
    { key: "waiting", header: "Waiting", align: "right", cell: (it) => <span title={absFmt.format(new Date(it.created))}>{rel(it.created)}</span> },
  ];
  const blocking = items.filter((it) => it.kind !== "idle" || it.openItems?.length > 0).length;
  return (
    <main id="main" className={`flex flex-col gap-4 p-3 sm:p-6 ${panelOpen ? "max-[899px]:hidden" : ""}`}>
      {/* On phones the top bar shows the page's name; the heading stays for screen readers. */}
      <h1 className="m-0 text-page-title max-sm:sr-only">Inbox</h1>
      <Card>
        <CardHeader>
          <CardTitle>Waiting requests</CardTitle>
          {items.length > 0 && (
            <Badge tone={blocking ? "warning" : "success"}>
              {blocking ? `${items.length} waiting · ${blocking} need a decision` : `${items.length} waiting`}
            </Badge>
          )}
          <span className="flex-1" />
          {/* The list follows the broker live; only a stale list says how old it is. */}
          {updated && !connected && <span className="flex items-center gap-1 text-caption text-muted"><TriangleAlert className="size-3.5 text-warning" aria-hidden />Last updated {timeFmt.format(updated)} · Not connected</span>}
          <Button asChild variant="primary" size="sm"><a href="#/inbox/new">New session</a></Button>
        </CardHeader>
        <DataTable columns={columns} rows={items} rowKey={(it) => it.id} label="Waiting requests"
          status={updated ? "ready" : "loading"} object="waiting requests"
          selected={(it) => it.id === openId} onRowClick={(it) => { location.hash = `#/inbox/r/${it.id}`; }}
          empty={<EmptyState icon={InboxIcon} title="No waiting requests">
            Permission prompts, questions and finished sessions with their “Still open:” points from all agents appear here.
          </EmptyState>} />
      </Card>
    </main>
  );
}
