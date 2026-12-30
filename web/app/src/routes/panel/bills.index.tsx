// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { Fragment } from "react";
import { OldBills } from "../../components/billing/OldBills.tsx";
import { OwnBills } from "../../components/billing/OwnBills.tsx";
import { PaysWith } from "../../components/billing/PaysWith.tsx";
import { customersWith, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/panel/bills/")({ component: BillsPage });

/** What a customer was billed, and what they paid. */
function BillsPage() {
  const me = useCurrentUser().data;
  const customers = customersWith(me, Permission.BillingRead);
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Bills</h1>
        <p className="text-fg-muted">What you were billed, and what you paid.</p>
      </div>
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
