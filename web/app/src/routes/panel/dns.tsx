// SPDX-License-Identifier: AGPL-3.0-only

import { PageHead } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { ManyZones } from "../../components/domains/ManyZones.tsx";

export const Route = createFileRoute("/panel/dns")({ component: DnsPage });

/** The DNS of all domains of whoever is signed in. */
function DnsPage() {
  return (
    <div className="flex flex-col gap-6">
      <PageHead title="The DNS of your domains">
        All domains in your projects whose DNS is here. The page of a domain has all of its records.
      </PageHead>
      <ManyZones />
    </div>
  );
}
