// SPDX-License-Identifier: AGPL-3.0-only

import { Card } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { AreaShell, type NavItem } from "../../components/AreaShell.tsx";

export const Route = createFileRoute("/store/")({ component: Store });

const nav: NavItem[] = [
  { label: "Plans", to: "/store" },
  { label: "Domains", milestone: "P3" },
  { label: "Cart", milestone: "P3" },
];

function Store() {
  return (
    <AreaShell area="Storefront" nav={nav}>
      <h1 className="text-2xl font-semibold">Plans</h1>
      <div className="mt-6 max-w-2xl">
        <Card title="Coming with commerce">
          <p className="text-fg-muted">
            The storefront, with domain search and one-click checkout (Apple Pay, Google Pay, cards
            and local payment methods), arrives in milestone P3.
          </p>
        </Card>
      </div>
    </AreaShell>
  );
}
