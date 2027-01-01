// SPDX-License-Identifier: AGPL-3.0-only

import type { OddPayment } from "@innkeeper/api";
import { Card } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { formatTime, sentence } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";

/** Payments that are not what was asked for. Nothing of them is in the books. */
export function OddPayments({ payments }: { payments: OddPayment[] }) {
  return (
    <Card
      title="Payments that Innkeeper did not book"
      description="They are not what it asked for, so somebody has to look at them at Stripe. Then write the money down for the customer, or give it back there."
    >
      <ul
        aria-label="Payments that were not booked"
        className="flex flex-col divide-y divide-line text-sm"
      >
        {payments.map((p) => (
          <li key={p.paymentId} className="flex flex-col gap-1 py-2">
            <span>
              {p.at && `${formatTime(p.at)}, `}
              {p.customerId ? (
                <Link
                  to="/console/bills/$customerId/$invoiceId"
                  params={{ customerId: p.customerId, invoiceId: p.invoiceId }}
                  className="font-medium underline underline-offset-4"
                >
                  {p.customerName}, {p.invoiceNumber}
                </Link>
              ) : (
                p.invoiceNumber
              )}
              {p.amount && `, ${moneyText(p.amount)}`}
            </span>
            <span>{sentence(p.problem)}</span>
            <span className="font-mono text-xs break-all text-fg-muted">{p.paymentId}</span>
          </li>
        ))}
      </ul>
    </Card>
  );
}
