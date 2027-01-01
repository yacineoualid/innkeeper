// SPDX-License-Identifier: AGPL-3.0-only

import { PageHead } from "@innkeeper/ui";
import { createFileRoute, Link } from "@tanstack/react-router";
import { Interface } from "../../components/programs/Interface.tsx";

export const Route = createFileRoute("/panel/programs_/interface")({ component: InterfacePage });

/** What programs can call (ADR-0057). */
function InterfacePage() {
  return (
    <div className="flex flex-col gap-6">
      <PageHead title="What programs can call" back={<Link to="/panel/programs">Programs</Link>} />
      <Interface whose="customer" />
    </div>
  );
}
