// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { DiskForecast } from "../../components/servers/DiskForecast.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/servers_/$serverId_/disk")({
  component: DiskPage,
  // Where the disk is mounted.
  validateSearch: (search): { path?: string } =>
    typeof search.path === "string" ? { path: search.path } : {},
});

function DiskPage() {
  const { serverId } = Route.useParams();
  const { path = "/" } = Route.useSearch();
  return can(useCurrentUser().data, Permission.NodesRead) ? (
    <DiskForecast nodeId={serverId} path={path} />
  ) : (
    <Notice tone="warning">Your role does not include servers.</Notice>
  );
}
