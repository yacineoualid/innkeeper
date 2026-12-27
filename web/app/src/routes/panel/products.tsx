// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { Fragment } from "react";
import { BuyerCard } from "../../components/sales/BuyerCard.tsx";
import { OwnProducts } from "../../components/sales/OwnProducts.tsx";
import { OwnTerms } from "../../components/sales/OwnTerms.tsx";
import { customersWith, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/panel/products")({ component: ProductsPage });

/** What a customer has, and what they pay for it. */
function ProductsPage() {
  const me = useCurrentUser().data;
  const customers = customersWith(me, Permission.BillingRead);
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">What you have</h1>
        <p className="text-fg-muted">
          Your products, and what they cost. To change one, ask your host.
        </p>
      </div>
      {me && customers.length === 0 && (
        <Notice tone="warning">Your role does not include what is paid for.</Notice>
      )}
      {customers.map((c) => (
        <Fragment key={c.customerId}>
          <OwnProducts
            customerId={c.customerId}
            title={customers.length === 1 ? "Products" : c.name}
            canManage={c.permissions.includes(Permission.BillingManage)}
          />
          <BuyerCard
            customerId={c.customerId}
            title={customers.length === 1 ? "Billing details" : `Billing details of ${c.name}`}
            canManage={c.permissions.includes(Permission.BillingManage)}
          />
          <OwnTerms customerId={c.customerId} name={customers.length === 1 ? undefined : c.name} />
        </Fragment>
      ))}
    </div>
  );
}
