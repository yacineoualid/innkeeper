// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute, Link } from "@tanstack/react-router";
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
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <Link to="/console/programs" className="text-sm text-fg-muted underline underline-offset-4">
          Programs
        </Link>
        <h1 className="text-2xl font-semibold">What happened</h1>
        <p className="text-fg-muted">
          Programs can hear of it when something happens, such as a new customer or a bill that is
          paid. They can also ask for the last 30 days, at the path /events.
        </p>
      </div>
      {me && <Hooks resellerId={resellerId} />}
    </div>
  );
}
