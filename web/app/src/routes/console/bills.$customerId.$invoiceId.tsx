// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute, Link } from "@tanstack/react-router";
import { InvoicePage } from "../../components/billing/InvoicePage.tsx";
import { ForFirm } from "../../lib/firm.tsx";
import { Permission } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/bills/$customerId/$invoiceId")({ component: Bill });

/** A customer's bill, for whoever wrote it. */
function Bill() {
  const { customerId, invoiceId } = Route.useParams();
  const navigate = Route.useNavigate();
  const { can, firmId, former, resellerId } = useSide();
  return (
    <ForFirm id={firmId} resellerId={resellerId}>
      <InvoicePage
        key={invoiceId}
        customerId={customerId}
        invoiceId={invoiceId}
        area="console"
        canManage={can(Permission.SalesManage)}
        back={
          customerId === "gone" || former ? (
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
    </ForFirm>
  );
}
