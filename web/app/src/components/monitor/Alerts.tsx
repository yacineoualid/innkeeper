// SPDX-License-Identifier: AGPL-3.0-only

import { timestampMs } from "@bufbuild/protobuf/wkt";
import { useQuery } from "@connectrpc/connect-query";
import { type Alert, AlertKind, MonitorService } from "@innkeeper/api";
import { Badge, Card, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { alertName } from "../../lib/monitor.ts";
import { sectionParams } from "../../lib/projects.ts";
import { isStaff, useCurrentUser } from "../../lib/session.ts";

function useAlerts(accountId = "") {
  return useQuery(
    MonitorService.method.listAlerts,
    { accountId },
    { refetchInterval: 60_000, retry: false },
  );
}

const lasts = (a: Alert) => a.endedAt === undefined;

/** What is wrong with servers and sites, for the console's first page. */
export function AlertsCard() {
  const { data, error, isPending } = useAlerts();
  const open = data?.alerts.filter(lasts) ?? [];
  const ended = data?.alerts.filter((a) => !lasts(a)) ?? [];
  return (
    <Card title="Alerts">
      <div className="flex flex-col gap-3 text-sm">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && open.length === 0 && <p>Nothing is wrong with the servers and sites.</p>}
        {open.length > 0 && <AlertList label="Alerts" alerts={open} />}
        {ended.length > 0 && (
          <details>
            <summary className="w-fit cursor-pointer rounded text-fg-muted underline-offset-4 hover:underline">
              Over in the last 7 days: {ended.length}
            </summary>
            <div className="mt-3">
              <AlertList label="Alerts that are over" alerts={ended} />
            </div>
          </details>
        )}
      </div>
    </Card>
  );
}

function AlertList({ label, alerts }: { label: string; alerts: Alert[] }) {
  return (
    <ul aria-label={label} className="flex flex-col gap-3">
      {alerts.map((a) => (
        <li key={a.id} className="flex flex-col gap-1">
          <div className="flex flex-wrap items-center gap-2">
            {a.accountId ? (
              <Link
                to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
                params={sectionParams(a.accountId, a.siteId ? "sites" : "overview")}
                className="font-medium break-all underline-offset-4 hover:underline"
              >
                {a.project}
              </Link>
            ) : (
              <Link
                to="/console/servers/$serverId"
                params={{ serverId: a.nodeId }}
                className="font-medium break-all underline-offset-4 hover:underline"
              >
                {a.server}
              </Link>
            )}
            <Badge tone={lasts(a) ? (a.grave ? "danger" : "warning") : "neutral"}>
              {alertName(a.kind)}
            </Badge>
          </div>
          <p className="break-words text-fg-muted">
            {a.summary} {when(a)}
          </p>
        </li>
      ))}
    </ul>
  );
}

function when(a: Alert): string {
  return lasts(a)
    ? `Since ${formatTime(a.beganAt)}.`
    : `From ${formatTime(a.beganAt)} to ${formatTime(a.endedAt)}.`;
}

/** What is wrong now with a project's sites, or with a server and its sites. */
export function AlertNotices({
  accountId,
  nodeId,
  only,
  ofProjects = false,
}: {
  accountId?: string;
  nodeId?: string;
  /** Of a server, only what is about its projects and their sites: what is about the server itself is lit. */
  ofProjects?: boolean;
  /** Of this kind alone. */
  only?: AlertKind;
}) {
  const { data } = useAlerts(accountId);
  const staff = isStaff(useCurrentUser().data);
  const open = (data?.alerts ?? [])
    .filter(
      (a) =>
        lasts(a) &&
        (!nodeId || a.nodeId === nodeId) &&
        (!only || a.kind === only) &&
        (!ofProjects || a.accountId !== ""),
    )
    .toSorted((a, b) => began(b) - began(a));
  return open.map((a) => (
    <Notice key={a.id} tone={a.grave ? "danger" : "warning"}>
      {a.summary} {when(a)}
      {a.kind === AlertKind.PROJECT && a.accountId === accountId && (
        <p className="mt-2">
          {a.grave &&
            "Uploads, sign-ins and updates fail, and programs say “Disk quota exceeded” or “No space left on device”. "}
          Delete what is not needed, such as old logs, archives and copies in{" "}
          <Link
            to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
            params={sectionParams(accountId, "files")}
            className="underline underline-offset-4"
          >
            Files
          </Link>
          , or{" "}
          {staff
            ? "raise the project’s limit in the console, under Hosting accounts."
            : "ask your host for more space."}
        </p>
      )}
    </Notice>
  ));
}

const began = (a: Alert) => (a.beganAt ? timestampMs(a.beganAt) : 0);
