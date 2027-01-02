// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  BackupService,
  MonitorService,
  type Node,
  NodeService,
  NodeStatus,
  type ServerLoad,
} from "@innkeeper/api";
import { Card, Notice, textLink } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { errorMessage } from "../../lib/errors.ts";
import { fullest, memoryOf, nightText } from "../../lib/overview.ts";
import { Permission } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";

const percent = (share: number) => `${Math.round(share * 100)}%`;

/** From here on, somebody should look at it. */
const nearlyFull = 0.85;

/** How much of something is in use. The number says it, and the bar shows it. */
function Share({ of, full }: { of: number | undefined; full?: boolean }) {
  if (of === undefined) return <span className="text-fg-muted">Not known</span>;
  return (
    <>
      <span className="font-medium tabular-nums">{percent(of)}</span>
      <span
        aria-hidden
        className="mt-1.5 block h-2 overflow-hidden rounded-full bg-track forced-colors:border"
      >
        <span
          className={`block h-full rounded-full forced-colors:bg-[CanvasText] ${full && of >= nearlyFull ? "bg-lamp" : "bg-fg"}`}
          style={{ width: percent(Math.min(of, 1)) }}
        />
      </span>
    </>
  );
}

/** How busy and how full each server is, and whether all was backed up (ADR-0083). */
export function ServersNow() {
  const { can } = useSide();
  const sees = can(Permission.NodesRead);
  const nodes = useQuery(NodeService.method.listNodes, {}, { enabled: sees });
  const loads = useQuery(
    MonitorService.method.listServerLoads,
    {},
    { enabled: sees, refetchInterval: 60_000, retry: false },
  ).data;
  const backups = useQuery(
    BackupService.method.listBackupProblems,
    {},
    { enabled: can(Permission.ProjectsRead), retry: false },
  ).data;
  if (!sees) return null;
  const by = new Map(loads?.servers.map((l) => [l.nodeId, l]));
  const here = nodes.data?.nodes.filter((n) => n.status !== NodeStatus.REMOVED) ?? [];
  return (
    <Card
      title="Servers"
      actions={
        <Link to="/console/servers" className={`text-sm ${textLink}`}>
          All about them
        </Link>
      }
    >
      <div className="flex flex-col gap-3 text-sm">
        {nodes.error && <Notice tone="danger">{errorMessage(nodes.error)}</Notice>}
        {nodes.data && here.length === 0 && <p className="text-fg-muted">There is none yet.</p>}
        {here.length > 0 && (
          // It is wider than a phone, and then moves by itself: whoever uses the keyboard can move it, too.
          // biome-ignore lint/a11y/noNoninteractiveTabindex: see above
          <section aria-label="Servers now" tabIndex={0} className="-mx-1 overflow-x-auto px-1">
            <table className="w-full min-w-120 border-collapse">
              <thead>
                <tr className="text-start text-fg-muted">
                  {["Name", "Processor", "Memory", "Disk"].map((h) => (
                    <th key={h} scope="col" className="py-2 pe-4 text-start font-medium">
                      {h}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody className="divide-y divide-line border-t border-line">
                {here.map((n) => (
                  <Server key={n.id} node={n} load={by.get(n.id)} />
                ))}
              </tbody>
            </table>
          </section>
        )}
        {backups?.hasPlace && (
          <p className="text-fg-muted">{nightText(backups.projects, backups.problems.length)}</p>
        )}
      </div>
    </Card>
  );
}

function Server({ node: n, load }: { node: Node; load: ServerLoad | undefined }) {
  const up = n.status === NodeStatus.ONLINE;
  // What a server told before it went quiet says nothing of now.
  const now = up && load?.state ? load : undefined;
  return (
    <tr className="align-top">
      <th scope="row" className="py-3 pe-4 text-start font-normal">
        <span className="flex items-center gap-2">
          <span
            aria-hidden
            className={`size-2.5 shrink-0 rounded-full ${up ? "bg-success-fg" : "bg-danger-fg"}`}
          />
          <Link
            to="/console/servers/$serverId"
            params={{ serverId: n.id }}
            className="font-semibold underline-offset-4 [overflow-wrap:anywhere] hover:underline"
          >
            {n.name}
          </Link>
        </span>
        <span className="text-fg-muted">
          {up
            ? load && (load.projects === 1 ? "One project" : `${load.projects} projects`)
            : "Does not answer"}
        </span>
      </th>
      <td className="min-w-24 py-3 pe-4">
        <Share of={now?.cpu} />
      </td>
      <td className="min-w-24 py-3 pe-4">
        <Share of={now && memoryOf(now)} />
      </td>
      <td className="min-w-24 py-3">
        <Share of={now && fullest(now)} full />
      </td>
    </tr>
  );
}
