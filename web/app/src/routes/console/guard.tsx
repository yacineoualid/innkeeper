// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { Guard } from "../../components/guard/Guard.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/guard")({ component: GuardPage });

function GuardPage() {
  const me = useCurrentUser().data;
  return can(me, Permission.NodesRead) ? (
    <Guard canManage={can(me, Permission.NodesManage)} />
  ) : (
    <Notice tone="warning">Your role does not include servers.</Notice>
  );
}
