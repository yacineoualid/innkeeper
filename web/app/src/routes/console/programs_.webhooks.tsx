// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { Hooks } from "../../components/programs/Hooks.tsx";
import { Permission, useCurrentUser } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/programs_/webhooks")({ component: HooksPage });

/** Programs that are told what happened (ADR-0057). */
function HooksPage() {
  const me = useCurrentUser().data;
  const { can, resellerId, staff } = useSide();
  if (me && !can(staff ? Permission.StaffManage : Permission.ProgramsManage))
    return <Notice tone="warning">Only owners look after programs.</Notice>;
  return me && <Hooks resellerId={resellerId} />;
}
