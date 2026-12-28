import { AgentChip } from "@/components/common";
import { roleSeats, tierWord } from "@/lib/teamroles";

// TeamRoles: a team started from a playbook, by role, with the seats its
// spawned tasks hold. phei keeps the team at the playbook's latest version.
export function TeamRoles({ team, tasks }) {
  const pb = team.playbook;
  return (
    <section aria-label="Roles" className="flex flex-col gap-2">
      <p className="m-0 text-caption text-muted">Playbook {pb.name}, version {pb.version}</p>
      <ul className="m-0 flex list-none flex-col gap-1.5 p-0">
        {roleSeats(team, tasks).map((r) => (
          <li key={r.name} data-role={r.name} className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-table">
            <span className="font-medium">{r.name}</span>
            {(r.agents || []).map((a) => <AgentChip key={a} agent={a} />)}
            <span className="text-caption text-muted">
              {r.name === "lead" ? "leads" : `${tierWord(r.tier)} · ${r.used} of ${r.seats} ${r.seats === 1 ? "seat" : "seats"} busy`}
              {r.review ? " · reviews done tasks" : ""}
              {r.for?.length ? ` · for ${r.for.join(", ")}` : ""}
            </span>
          </li>
        ))}
      </ul>
    </section>
  );
}
