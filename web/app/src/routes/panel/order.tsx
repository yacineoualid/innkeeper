// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute, Link } from "@tanstack/react-router";
import { HaveBack } from "../../components/domains/HaveBack.tsx";
import { OrderDomain } from "../../components/domains/OrderDomain.tsx";
import { OrderMore } from "../../components/sales/OrderMore.tsx";
import { customersWith, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/panel/order")({
  validateSearch: (
    search: Record<string, unknown>,
  ): { customer?: string; what?: "domain"; product?: string; back?: string } => ({
    ...(typeof search.customer === "string" && { customer: search.customer }),
    ...(search.what === "domain" && { what: "domain" }),
    ...(typeof search.product === "string" && { product: search.product }),
    ...(typeof search.back === "string" && { back: search.back }),
  }),
  component: OrderPage,
});

/** Where a customer orders something more, or a domain, or has one back. */
function OrderPage() {
  const { customer, what, product, back } = Route.useSearch();
  const me = useCurrentUser().data;
  const all = customersWith(me, Permission.BillingManage);
  if (!me) return null;
  const chosen = all.find((c) => c.customerId === customer) ?? all[0];
  if (!chosen) {
    return <Notice tone="warning">Your role does not include ordering something.</Notice>;
  }
  return (
    <div className="flex flex-col gap-6">
      {all.length > 1 && !back && (
        <nav aria-label="For whom" className="flex flex-wrap gap-x-4 gap-y-1 text-sm">
          {all.map((c) => (
            <Link
              key={c.customerId}
              to="/panel/order"
              search={{ customer: c.customerId, what }}
              aria-current={c === chosen ? "page" : undefined}
              className={c === chosen ? "font-medium" : "underline underline-offset-4"}
            >
              {c.name}
            </Link>
          ))}
        </nav>
      )}
      {back ? (
        <HaveBack customerId={chosen.customerId} domainId={back} />
      ) : what === "domain" ? (
        <OrderDomain key={chosen.customerId} customerId={chosen.customerId} />
      ) : (
        <OrderMore key={chosen.customerId} customerId={chosen.customerId} product={product} />
      )}
    </div>
  );
}
