// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { Updates } from "../../components/updates/Updates.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/updates")({ component: UpdatesPage });

function UpdatesPage() {
  const me = useCurrentUser().data;
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Updates</h1>
        <p className="text-fg-muted">Newer versions of Innkeeper, and what they change.</p>
      </div>
      {can(me, Permission.NodesRead) ? (
        <Updates canManage={can(me, Permission.NodesManage)} />
      ) : (
        <Notice tone="warning">Your role does not include servers.</Notice>
      )}
    </div>
  );
}
