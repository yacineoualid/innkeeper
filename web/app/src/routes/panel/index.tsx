// SPDX-License-Identifier: AGPL-3.0-only

import { Card } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { AreaShell, type NavItem } from "../../components/AreaShell.tsx";

export const Route = createFileRoute("/panel/")({ component: Panel });

const nav: NavItem[] = [
  { label: "Home", to: "/panel" },
  { label: "Sites", milestone: "P2" },
  { label: "Email", milestone: "P2" },
  { label: "Domains", milestone: "P3" },
  { label: "Billing", milestone: "P3" },
  { label: "Support", milestone: "P3" },
];

function Panel() {
  return (
    <AreaShell area="Customer panel" nav={nav}>
      <h1 className="text-2xl font-semibold">Welcome</h1>
      <div className="mt-6 max-w-2xl">
        <Card title="One panel for everything">
          <p className="text-fg-muted">
            Customers will manage their sites, email, domains, invoices and support tickets here,
            with a single sign-in. The first screens arrive in milestone P2.
          </p>
        </Card>
      </div>
    </AreaShell>
  );
}
