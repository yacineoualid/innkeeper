// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { OneCustomer } from "../../components/customers/one/OneCustomer.tsx";
import { Permission, useCurrentUser } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/customers_/$customerId")({ component: Page });

function Page() {
  const { customerId } = Route.useParams();
  const me = useCurrentUser().data;
  const { can } = useSide();
  return can(Permission.CustomersRead) ? (
    <OneCustomer key={customerId} id={customerId} myId={me?.user?.id} />
  ) : (
    <Notice tone="warning">Your role does not include customers.</Notice>
  );
}
