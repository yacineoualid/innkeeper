// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute, Link } from "@tanstack/react-router";
import { InvoicePage } from "../../components/billing/InvoicePage.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/bills/$customerId/$invoiceId")({ component: Bill });

/** A customer's bill, for the staff. */
function Bill() {
  const { customerId, invoiceId } = Route.useParams();
  const navigate = Route.useNavigate();
  const me = useCurrentUser().data;
  return (
    <InvoicePage
      key={invoiceId}
      customerId={customerId}
      invoiceId={invoiceId}
      area="console"
      canManage={can(me, Permission.SalesManage)}
      back={
        customerId === "gone" ? (
          <Link
            to="/console/sales/{-$section}"
            params={{ section: "bills" }}
            className="text-sm text-fg-muted underline-offset-4 hover:underline"
          >
            All bills
          </Link>
        ) : (
          <Link
            to="/console/customers/$customerId"
            params={{ customerId }}
            className="text-sm text-fg-muted underline-offset-4 hover:underline"
          >
            The customer
          </Link>
        )
      }
      onRemoved={() => navigate({ to: "/console/customers/$customerId", params: { customerId } })}
    />
  );
}
