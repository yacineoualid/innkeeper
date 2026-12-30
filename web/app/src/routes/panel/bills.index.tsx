// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { Fragment } from "react";
import { AskedBill, OldBills } from "../../components/billing/OldBills.tsx";
import { OwnBills } from "../../components/billing/OwnBills.tsx";
import { PaysWith } from "../../components/billing/PaysWith.tsx";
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
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Bills</h1>
        <p className="text-fg-muted">What you were billed, and what you paid.</p>
      </div>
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
        <Fragment key={c.customerId}>
          <PaysWith
            customerId={c.customerId}
            title={
              customers.length === 1
                ? "How your bills are paid"
                : `How the bills of ${c.name} are paid`
            }
            canManage={c.permissions.includes(Permission.BillingManage)}
          />
          <OwnBills
            customerId={c.customerId}
            title={customers.length === 1 ? "Your bills" : `Bills of ${c.name}`}
          />
          <OldBills customerId={c.customerId} own />
        </Fragment>
      ))}
    </div>
  );
}
