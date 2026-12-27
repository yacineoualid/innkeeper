// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute, Link } from "@tanstack/react-router";
import { InvoicePage } from "../../components/billing/InvoicePage.tsx";

export const Route = createFileRoute("/panel/bills/$customerId/$invoiceId")({ component: Bill });

/** A bill, for the customer. */
function Bill() {
  const { customerId, invoiceId } = Route.useParams();
  return (
    <InvoicePage
      key={invoiceId}
      customerId={customerId}
      invoiceId={invoiceId}
      area="panel"
      back={
        <Link
          to="/panel/products"
          className="text-sm text-fg-muted underline-offset-4 hover:underline"
        >
          What you have
        </Link>
      }
    />
  );
}
