// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { ResellerPlans } from "../../components/resellers/ResellerPlans.tsx";
import { Resellers } from "../../components/resellers/Resellers.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/resellers")({ component: ResellersPage });

function ResellersPage() {
  const me = useCurrentUser().data;
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Resellers</h1>
        <p className="text-fg-muted">
          A reseller is a customer of yours who has customers here. They give these projects and
          plans, within what you let them have, and see nothing of your other customers or of your
          servers.
        </p>
      </div>
      {can(me, Permission.CustomersRead) ? (
        <>
          <Resellers />
          {can(me, Permission.PlansRead) && (
            <ResellerPlans canManage={can(me, Permission.PlansManage)} />
          )}
        </>
      ) : (
        <Notice tone="warning">Your role does not include customers.</Notice>
      )}
    </div>
  );
}
