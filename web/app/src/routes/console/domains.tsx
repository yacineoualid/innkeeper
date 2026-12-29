// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { ManyZones } from "../../components/domains/ManyZones.tsx";
import { Permission } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/domains")({ component: DomainsPage });

/** The DNS of all domains here, or of those of a reseller's customers. */
function DomainsPage() {
  const { can, resellerId, staff } = useSide();
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Domains</h1>
        <p className="text-fg-muted">
          {staff
            ? "All domains whose DNS is here."
            : "The domains of your customers whose DNS is here."}{" "}
          The page of a domain has all of its records, and every version of them.
        </p>
      </div>
      {can(Permission.ProjectsRead) || (staff && can(Permission.HostingRead)) ? (
        <ManyZones resellerId={resellerId} whose />
      ) : (
        <Notice tone="warning">Your role does not include domains.</Notice>
      )}
    </div>
  );
}
