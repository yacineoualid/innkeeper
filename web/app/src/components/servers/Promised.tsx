// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { AccountState, HostingService, MonitorService, TimeRange } from "@innkeeper/api";
import { Card } from "@innkeeper/ui";
import { formatSize } from "../../lib/monitor.ts";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";
import { useHasPlans } from "../plans/PlanChoice.tsx";

const GiB = 1024 ** 3;

/** The memory that all projects may have together: the agent's reserve.go has the same. */
export const memoryForProjects = (total: number) =>
  total - Math.min(Math.max(total / 4, GiB), 8 * GiB, total / 2);

/** How often something is promised, such as "2.5 times what there is". */
export function describePromise(promised: number, there: number): string {
  if (there <= 0) return "";
  const times = promised / there;
  if (times <= 1) return "There is as much.";
  return `That is ${times.toLocaleString("en", { maximumFractionDigits: 1 })} times what there is.`;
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
  const rows = [
    cpus > 0 && {
      name: "CPU",
      promised: `${(sum((l) => l.cpuPercent) / 100).toLocaleString("en")} cores of ${cpus}`,
      note: describePromise(sum((l) => l.cpuPercent) / 100, cpus),
    },
    memory > 0 && {
      name: "Memory",
      promised: `${formatSize(sum((l) => Number(l.memoryBytes)))} of ${formatSize(memory)}`,
      note: describePromise(
        sum((l) => Number(l.memoryBytes)),
        memory,
      ),
    },
    home && {
      name: "Disk space",
      promised: `${formatSize(sum((l) => Number(l.diskBytes)))} of ${formatSize(Number(home.sizeBytes))}`,
      note: [
        describePromise(
          sum((l) => Number(l.diskBytes)),
          Number(home.sizeBytes),
        ),
        free > 0 && `${free} ${free === 1 ? "project has" : "projects have"} no limit.`,
      ]
        .filter(Boolean)
        .join(" "),
    },
  ].filter((r) => !!r);
  return (
    <Card
      title="Promised to projects"
      description={`What the limits of ${projects.length === 1 ? "one project" : `${projects.length} projects`} add up to, beside what the server has for them. More than there is works as long as few use all they have.`}
    >
      <dl className="grid gap-x-6 gap-y-3 text-sm sm:grid-cols-[max-content_1fr]">
        {rows.map((r) => (
          <div key={r.name} className="contents">
            <dt className="text-fg-muted">{r.name}</dt>
            <dd>
              {r.promised}. {r.note}
            </dd>
          </div>
        ))}
      </dl>
    </Card>
  );
}
