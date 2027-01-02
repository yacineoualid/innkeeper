// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { ServersPage } from "../../components/servers/ServersPage.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/servers")({ component: Servers });

function Servers() {
  const me = useCurrentUser().data;
  return can(me, Permission.NodesRead) ? (
    <ServersPage canManage={can(me, Permission.NodesManage)} />
  ) : (
    <Notice tone="warning">Your role does not include servers.</Notice>
  );
}
