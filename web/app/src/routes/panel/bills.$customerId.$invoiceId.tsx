// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { OwnBill } from "../../components/billing/own/OwnBill.tsx";

export const Route = createFileRoute("/panel/bills/$customerId/$invoiceId")({ component: Bill });

/** A bill, for the customer. */
function Bill() {
  const { customerId, invoiceId } = Route.useParams();
  return <OwnBill key={invoiceId} customerId={customerId} invoiceId={invoiceId} />;
}
