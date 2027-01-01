// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { MoveList } from "../../components/moves/MoveList.tsx";
import { OldServerList } from "../../components/moves/OldServerList.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/moves/")({ component: MovesPage });

function MovesPage() {
  const me = useCurrentUser().data;
  return (
    <div className="flex flex-col gap-6">
      {can(me, Permission.NodesManage) ? (
        <>
          <OldServerList />
          <MoveList />
        </>
      ) : (
        <Notice tone="warning">Your role does not include moving accounts here.</Notice>
      )}
    </div>
  );
}
