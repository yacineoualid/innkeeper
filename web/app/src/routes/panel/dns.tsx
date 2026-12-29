// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { ManyZones } from "../../components/domains/ManyZones.tsx";

export const Route = createFileRoute("/panel/dns")({ component: DnsPage });

/** The DNS of all domains of whoever is signed in. */
function DnsPage() {
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">The DNS of your domains</h1>
        <p className="text-fg-muted">
          All domains in your projects whose DNS is here. The page of a domain has all of its
          records.
        </p>
      </div>
      <ManyZones />
    </div>
  );
}
