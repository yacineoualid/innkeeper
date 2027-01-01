// SPDX-License-Identifier: AGPL-3.0-only

import { Card, Notice, PageHead } from "@innkeeper/ui";
import { createFileRoute, Link } from "@tanstack/react-router";
import { SetAside } from "../../components/support/SetAside.tsx";
import { Permission } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/support/aside")({ component: Aside });

/** Emails that are in no ticket. */
function Aside() {
  const { can, staff } = useSide();
  return (
    <div className="flex flex-col gap-6">
      <PageHead title="Set aside" back={<Link to="/console/support">Tickets</Link>} />
      {staff && can(Permission.SupportRead) ? (
        <Card title="Emails that are in no ticket">
          <SetAside canAnswer={can(Permission.SupportAnswer)} />
        </Card>
      ) : (
        <Notice tone="warning">Your role does not include these emails.</Notice>
      )}
    </div>
  );
}
