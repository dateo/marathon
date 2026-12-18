import { Inbox as InboxIcon, TriangleAlert } from "lucide-react";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Table, TableHead, TableRow, TableCell } from "@/components/ui/table";
import { AgentChip, KindBadge, EmptyState, useTick } from "@/components/common";
import { RegionState } from "@/components/ui/region-state";
import { useConnected } from "@/lib/connection";
import { absFmt, rel, shortPath, timeFmt } from "@/lib/format";

export function InboxPage({ items, updated, openId, panelOpen }) {
  useTick(30000);
  const connected = useConnected();
  // The Session column needs room: from 1024 px, and not beside an open flyout.
  const col = panelOpen ? "hidden" : "max-lg:hidden";
  const under = panelOpen ? "" : "lg:hidden";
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
        {!updated ? (
          <RegionState status="loading" object="waiting requests" className="px-4 pb-4" />
        ) : items.length === 0 ? (
          <EmptyState icon={InboxIcon} title="No waiting requests">
            Permission prompts, questions and finished sessions with their “Still open:” points from all agents appear here.
          </EmptyState>
        ) : (
          <>
          {/* Phones: one card per request, the whole card is the link. */}
          <ul className="m-0 flex list-none flex-col p-0 sm:hidden">
            {items.map((it) => (
              <li key={it.id} className="border-t border-line first:border-t-0">
                <a href={`#/inbox/r/${it.id}`} aria-current={it.id === openId ? "true" : undefined}
                  className="flex flex-col gap-1.5 px-4 py-3 text-fg no-underline active:bg-hover aria-[current]:bg-selected">
                  <span className="flex items-center justify-between gap-2">
                    <KindBadge kind={it.kind} background={it.background} open={it.openItems?.length} />
                    <span className="text-caption text-faint tabular-nums" title={absFmt.format(new Date(it.created))}>{rel(it.created)}</span>
                  </span>
                  <span className="line-clamp-2 font-medium">{it.summary || "Request"}</span>
                  {it.sessionTitle && <span data-session className="truncate text-caption text-muted">{it.sessionTitle}</span>}
                  <span className="flex min-w-0 items-center gap-2 text-caption">
                    <AgentChip agent={it.agent} />
                    <span className="truncate text-data text-faint" translate="no">{shortPath(it.cwd)}</span>
                  </span>
                  {it.status === "sending" && <span className="text-caption text-faint">Sending…</span>}
                  {it.status === "failed" && <span className="text-caption text-danger">Not sent</span>}
                </a>
              </li>
            ))}
          </ul>
          <div className="max-sm:hidden">
          <Table>
            <thead>
              <tr>
                <TableHead>Kind</TableHead>
                <TableHead className="max-sm:hidden">Agent</TableHead>
                <TableHead>Request</TableHead>
                <TableHead className={col}>Session</TableHead>
                <TableHead className="text-right max-sm:hidden">Waiting</TableHead>
              </tr>
            </thead>
            <tbody>
              {items.map((it) => (
                <TableRow key={it.id} selected={it.id === openId} onClick={(e) => { if (!e.target.closest("a")) location.hash = `#/inbox/r/${it.id}`; }}>
                  <TableCell><KindBadge kind={it.kind} background={it.background} open={it.openItems?.length} /></TableCell>
                  <TableCell className="max-sm:hidden"><AgentChip agent={it.agent} /></TableCell>
                  <TableCell className="w-full max-w-0">
                    <a href={`#/inbox/r/${it.id}`} className="block truncate font-medium text-fg no-underline hover:text-brand hover:underline">{it.summary || "Request"}</a>
                    <span className="sm:hidden"><AgentChip agent={it.agent} className="text-caption" /></span>
                    {it.sessionTitle && <span data-session-under className={`block truncate text-caption text-muted ${under}`}>{it.sessionTitle}</span>}
                    <span className="block truncate text-data text-faint" translate="no">{shortPath(it.cwd)}</span>
                    {it.status === "sending" && <span className="text-caption text-faint">Sending…</span>}
                    {it.status === "failed" && <span className="text-caption text-danger">Not sent</span>}
                  </TableCell>
                  <TableCell data-session className={`max-w-[16rem] truncate text-muted ${col}`} title={it.sessionTitle || undefined}>{it.sessionTitle || "–"}</TableCell>
                  <TableCell className="text-right tabular-nums max-sm:hidden" title={absFmt.format(new Date(it.created))}>{rel(it.created)}</TableCell>
                </TableRow>
              ))}
            </tbody>
          </Table>
          </div>
          </>
        )}
      </Card>
    </main>
  );
}
