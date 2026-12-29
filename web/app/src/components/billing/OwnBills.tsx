// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { InvoiceService, PaymentService } from "@innkeeper/api";
import { Card, Notice } from "@innkeeper/ui";
import { errorMessage } from "../../lib/errors.ts";
import { BalanceText, MovementItem } from "./CustomerAccount.tsx";
import { InvoiceTable } from "./InvoiceTable.tsx";

/** A customer's bills and payments, for its owners in the panel. */
export function OwnBills({ customerId, title }: { customerId: string; title: string }) {
  const account = useQuery(PaymentService.method.readAccount, { customerId });
  const bills = useQuery(InvoiceService.method.listInvoices, { customerId });
  const error = account.error ?? bills.error;
  return (
    <Card title={title}>
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {bills.isPending && <p className="text-fg-muted">Loading…</p>}
        {bills.data?.invoices.length === 0 && <p className="text-fg-muted">No bills yet.</p>}
        {account.data && account.data.balances.length > 0 && (
          <BalanceText balances={account.data.balances} own />
        )}
        {account.data?.others.map((o) => (
          <div key={o.sellerId}>
            <p className="text-sm font-medium">With {o.sellerName}, from before:</p>
            <BalanceText balances={o.balances} own />
          </div>
        ))}
        {bills.data && bills.data.invoices.length > 0 && (
          <InvoiceTable invoices={bills.data.invoices} label={title} area="panel" />
        )}
        {account.data && account.data.movements.length > 0 && (
          <details>
            <summary className="cursor-pointer text-sm font-medium">All that moved</summary>
            <ul aria-label="All that moved" className="divide-y divide-line">
              {account.data.movements.map((m) => (
                <MovementItem key={m.id} movement={m} />
              ))}
            </ul>
          </details>
        )}
      </div>
    </Card>
  );
}
