// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { ServerPage } from "../../components/servers/ServerPage.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/servers_/$serverId_/work")({ component: Server });

function Server() {
  const { serverId } = Route.useParams();
  const me = useCurrentUser().data;
  return can(me, Permission.NodesRead) ? (
    <ServerPage id={serverId} part="what" canManage={can(me, Permission.NodesManage)} />
  ) : (
    <Notice tone="warning">Your role does not include servers.</Notice>
  );
}
