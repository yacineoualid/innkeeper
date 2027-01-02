// SPDX-License-Identifier: AGPL-3.0-only

import { Notice, PageHead } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { AskedBill } from "../../components/billing/OldBills.tsx";
import { CustomerBills } from "../../components/billing/own/CustomerBills.tsx";
import { customersWith, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/panel/bills/")({
  component: BillsPage,
  /** The number of a bill from before, as an old address has it. */
  validateSearch: (search: Record<string, unknown>): { old?: number } => {
    const old = Number(search.old);
    return Number.isSafeInteger(old) && old > 0 ? { old } : {};
  },
});

/** What a customer was billed, and what they paid. */
function BillsPage() {
  const me = useCurrentUser().data;
  const { old } = Route.useSearch();
  const navigate = Route.useNavigate();
  const customers = customersWith(me, Permission.BillingRead);
  const only = customers.length === 1;
  return (
    <div className="flex flex-col gap-6">
      {!only && <PageHead title="Bills" />}
      {old !== undefined && customers.length > 0 && (
        <AskedBill
          customerIds={customers.map((c) => c.customerId)}
          id={BigInt(old)}
          onClose={() => void navigate({ search: {}, replace: true })}
        />
      )}
      {me && customers.length === 0 && (
        <Notice tone="warning">Your role does not include what is paid for.</Notice>
      )}
      {customers.map((c) => (
        <section
          key={c.customerId}
          aria-label={only ? "What you were billed" : `Bills of ${c.name}`}
          className="flex flex-col gap-6"
        >
          <CustomerBills
            customerId={c.customerId}
            head={(says) =>
              only ? (
                <PageHead title="Bills">{says}</PageHead>
              ) : (
                <div>
                  <h2 className="text-xl font-semibold [overflow-wrap:anywhere]">{c.name}</h2>
                  <p className="text-fg-muted">{says}</p>
                </div>
              )
            }
            canManage={c.permissions.includes(Permission.BillingManage)}
          />
        </section>
      ))}
    </div>
  );
}
