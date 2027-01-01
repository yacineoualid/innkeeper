// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute, Navigate } from "@tanstack/react-router";
import { PartOfCustomer } from "../../components/customers/one/Part.tsx";
import { customerPart } from "../../lib/oneCustomer.ts";
import { Permission, useCurrentUser } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/customers_/$customerId_/$part")({ component: Page });

function Page() {
  const { customerId, part: text } = Route.useParams();
  const me = useCurrentUser().data;
  const { can } = useSide();
  const part = customerPart(text);
  if (!part)
    return <Navigate to="/console/customers/$customerId" params={{ customerId }} replace />;
  return can(Permission.CustomersRead) ? (
    <PartOfCustomer key={customerId} id={customerId} part={part} myId={me?.user?.id} />
  ) : (
    <Notice tone="warning">Your role does not include customers.</Notice>
  );
}
