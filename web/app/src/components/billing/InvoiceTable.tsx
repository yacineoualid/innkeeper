// SPDX-License-Identifier: AGPL-3.0-only

import type { Invoice } from "@innkeeper/api";
import { Badge } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { owedText, paperName, stateOf } from "../../lib/billing.ts";
import { formatDate } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";

/** Bills and credit notes, each with a link to it. */
export function InvoiceTable({
  invoices,
  label,
  area,
  withCustomer = false,
}: {
  invoices: Invoice[];
  label: string;
  /** Whose pages the links lead to. */
  area: "console" | "panel";
  withCustomer?: boolean;
}) {
  // Somebody can have bought from two firms, one after the other (ADR-0069).
  const several = new Set(invoices.map((i) => i.sellerId)).size > 1;
  return (
    <ul aria-label={label} className="divide-y divide-line">
      {invoices.map((i) => {
        const state = stateOf(i);
        return (
          <li
            key={i.id}
            className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 py-3"
          >
            <div className="min-w-0">
              <p className="flex flex-wrap items-center gap-2">
                <Link
                  to={
                    area === "console"
                      ? "/console/bills/$customerId/$invoiceId"
                      : "/panel/bills/$customerId/$invoiceId"
                  }
                  params={{ customerId: i.customerId || "gone", invoiceId: i.id }}
                  className="font-medium underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
                >
                  {paperName(i)}
                </Link>
                {state && <Badge tone={state.tone}>{state.label}</Badge>}
              </p>
              <p className="text-sm break-words text-fg-muted">
                {withCustomer && `${i.customerName}${i.customerId ? "" : " (gone)"} · `}
                {several && `${i.sellerName} · `}
                {i.issuedOn && `${formatDate(i.issuedOn)} · `}
                {owedText(i)}
              </p>
            </div>
            <span className="font-medium tabular-nums">{i.gross && moneyText(i.gross)}</span>
          </li>
        );
      })}
    </ul>
  );
}
