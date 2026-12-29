// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute, Link } from "@tanstack/react-router";
import { OldServerPage } from "../../components/moves/OldServerPage.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/moves/from/$serverId")({ component: OneOldServer });

function OneOldServer() {
  const { serverId } = Route.useParams();
  const me = useCurrentUser().data;
  return (
    <div className="flex flex-col gap-6">
      <Link to="/console/moves" className="w-fit text-sm underline underline-offset-4">
        All moves
      </Link>
      {can(me, Permission.NodesManage) ? (
        <OldServerPage key={serverId} id={serverId} />
      ) : (
        <Notice tone="warning">Your role does not include moving accounts here.</Notice>
      )}
    </div>
  );
}
