// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { Staff } from "../../components/staff/Staff.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/staff")({ component: StaffPage });

function StaffPage() {
  const me = useCurrentUser().data;
  if (!can(me, Permission.StaffRead))
    return <Notice tone="warning">Your role does not include the staff list.</Notice>;
  return <Staff myId={me?.user?.id ?? ""} canManage={can(me, Permission.StaffManage)} />;
}
