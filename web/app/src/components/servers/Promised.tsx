// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { AccountState, HostingService, MonitorService, TimeRange } from "@innkeeper/api";
import { Card, Facts } from "@innkeeper/ui";
import { capital, inWords } from "../../lib/format.ts";
import { formatSize } from "../../lib/monitor.ts";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";
import { useHasPlans } from "../plans/PlanChoice.tsx";

const GiB = 1024 ** 3;

/** The memory that all projects may have together: the agent's reserve.go has the same. */
export const memoryForProjects = (total: number) =>
  total - Math.min(Math.max(total / 4, GiB), 8 * GiB, total / 2);

/** How often something is promised, such as ", 2.5 times"; nothing if there is as much. */
export function describePromise(promised: number, there: number): string {
  if (there <= 0 || promised <= there) return "";
  return `, ${(promised / there).toLocaleString("en", { maximumFractionDigits: 1 })} times`;
}

/**
 * What a server's projects were promised beside what it has (ADR-0035, decision
 * 9). Hosts promise more than there is on purpose, as few use all they have.
 */
export function Promised({ nodeId, cpus }: { nodeId: string; cpus: number }) {
  const me = useCurrentUser().data;
  const enabled = useHasPlans() && can(me, Permission.HostingRead);
  const { data } = useQuery(HostingService.method.listAccounts, {}, { enabled });
  const state = useQuery(
    MonitorService.method.getServerMetrics,
    { nodeId, range: TimeRange.HOUR },
    { enabled },
  ).data?.latest;
  if (!enabled || !data) return null;
  const projects = data.accounts.filter(
    (a) => a.nodeId === nodeId && a.state !== AccountState.REMOVING,
  );
  if (projects.length === 0) return null;
  const sum = (of: (l: NonNullable<(typeof projects)[number]["limits"]>) => number) =>
    projects.reduce((n, a) => n + (a.limits ? of(a.limits) : 0), 0);
  const free = projects.filter((a) => !a.limits?.diskBytes).length;
  const home =
    state?.disks.find((d) => d.path === "/home") ?? state?.disks.find((d) => d.path === "/");
  const memory = state ? memoryForProjects(Number(state.memoryTotal)) : 0;
  const row = (name: string, promised: number, there: number, write: (n: number) => string) => ({
    name,
    value: `${write(promised)} of ${write(there)}${describePromise(promised, there)}`,
    more: promised > there,
  });
  const number = (n: number) => n.toLocaleString("en");
  const rows = [
    cpus > 0 && row("Processors", sum((l) => l.cpuPercent) / 100, cpus, number),
    memory > 0 &&
      row(
        "Memory",
        sum((l) => Number(l.memoryBytes)),
        memory,
        formatSize,
      ),
    home &&
      row(
        "Disk",
        sum((l) => Number(l.diskBytes)),
        Number(home.sizeBytes),
        formatSize,
      ),
  ].filter((r) => !!r);
  return (
    <Card
      title={`Promised to ${projects.length === 1 ? "one project" : `${projects.length} projects`}`}
    >
      <div className="flex flex-col gap-3">
        <Facts facts={rows.map((r) => [r.name, r.value])} />
        <p className="text-fg-muted">
          {rows.some((r) => r.more)
            ? "More than there is works as long as few use all they have."
            : "There is as much of all of it."}
          {free > 0 &&
            ` ${capital(inWords(free))} ${free === 1 ? "has" : "have"} no limit for the disk.`}
        </p>
      </div>
    </Card>
  );
}
