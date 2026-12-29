// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute, Link } from "@tanstack/react-router";
import { Interface } from "../../components/programs/Interface.tsx";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/programs_/interface")({ component: InterfacePage });

/** What programs can call (ADR-0057). */
function InterfacePage() {
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <Link to="/console/programs" className="text-sm text-fg-muted underline underline-offset-4">
          Programs
        </Link>
        <h1 className="text-2xl font-semibold">What programs can call</h1>
      </div>
      <Interface whose={useSide().staff ? "host" : "reseller"} />
    </div>
  );
}
