// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { Notice } from "../../components/Form.tsx";
import { JoinTokens } from "../../components/servers/JoinTokens.tsx";
import { ServerList } from "../../components/servers/ServerList.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/servers")({ component: ServersPage });

function ServersPage() {
  const me = useCurrentUser().data;
  const canManage = can(me, Permission.NodesManage);
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Servers</h1>
        <p className="text-fg-muted">
          The servers of this installation. Each runs the Innkeeper agent, which keeps a connection
          open to the control plane. A server counts as online while it has been heard from in the
          last 90 seconds.
        </p>
      </div>
      {can(me, Permission.NodesRead) ? (
        <>
          <ServerList canManage={canManage} />
          <JoinTokens canManage={canManage} />
        </>
      ) : (
        <Notice tone="warning">Your role does not include servers.</Notice>
      )}
    </div>
  );
}
