// SPDX-License-Identifier: AGPL-3.0-only

import { PageHead } from "@innkeeper/ui";
import { createFileRoute, Link } from "@tanstack/react-router";
import { Interface } from "../../components/programs/Interface.tsx";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/programs_/interface")({ component: InterfacePage });

/** What programs can call (ADR-0057). */
function InterfacePage() {
  return (
    <div className="flex flex-col gap-6">
      <PageHead
        title="What programs can call"
        back={<Link to="/console/programs">Programs</Link>}
      />
      <Interface whose={useSide().staff ? "host" : "reseller"} />
    </div>
  );
}
