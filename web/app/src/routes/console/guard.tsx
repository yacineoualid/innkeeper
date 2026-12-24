// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { Guard } from "../../components/guard/Guard.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/guard")({ component: GuardPage });

function GuardPage() {
  const me = useCurrentUser().data;
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Guard</h1>
        <p className="text-fg-muted">
          Strangers try passwords on every server on the Internet, all day. Guard keeps out those
          who fail again and again.
        </p>
      </div>
      {can(me, Permission.NodesRead) ? (
        <Guard canManage={can(me, Permission.NodesManage)} />
      ) : (
        <Notice tone="warning">Your role does not include servers.</Notice>
      )}
    </div>
  );
}
