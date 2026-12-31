// SPDX-License-Identifier: AGPL-3.0-only

import { Notice, PageHead } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { CustomerHas } from "../../components/sales/own/CustomerHas.tsx";
import { customersWith, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/panel/products")({ component: ProductsPage });

/** What a customer has, and what they pay for it. */
function ProductsPage() {
  const me = useCurrentUser().data;
  const customers = customersWith(me, Permission.BillingRead);
  const only = customers.length === 1;
  return (
    <div className="flex flex-col gap-6">
      {!only && <PageHead title="What you have" />}
      {me && customers.length === 0 && (
        <Notice tone="warning">Your role does not include what is paid for.</Notice>
      )}
      {customers.map((c) => (
        <section
          key={c.customerId}
          aria-label={only ? "Your products" : c.name}
          className="flex flex-col gap-6"
        >
          <CustomerHas
            customerId={c.customerId}
            head={(says) =>
              only ? (
                <PageHead title="What you have">{says}</PageHead>
              ) : (
                <div>
                  <h2 className="text-xl font-semibold [overflow-wrap:anywhere]">{c.name}</h2>
                  <p className="text-fg-muted">{says}</p>
                </div>
              )
            }
            name={only ? undefined : c.name}
            canManage={c.permissions.includes(Permission.BillingManage)}
          />
        </section>
      ))}
    </div>
  );
}
