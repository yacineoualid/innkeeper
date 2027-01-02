// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { AdviceCard } from "../../components/advice/AdviceList.tsx";
import { AlertsCard } from "../../components/monitor/Alerts.tsx";
import { NeedsPage } from "../../components/needs/NeedsPage.tsx";
import { useMenuHere } from "../../lib/menuHere.ts";
import { Permission } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/needs")({ component: Page });

function Page() {
  const { resellerId, can } = useSide();
  const host = resellerId === "";
  return (
    <NeedsPage
      groups={useMenuHere()}
      home="/console"
      below={
        host && (
          <div className="grid items-start gap-4 lg:grid-cols-2">
            {can(Permission.HostingRead) && <AlertsCard />}
            {can(Permission.NodesRead) && <AdviceCard />}
          </div>
        )
      }
    />
  );
}
