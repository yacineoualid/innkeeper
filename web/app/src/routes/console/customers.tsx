// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { Customers } from "../../components/customers/Customers.tsx";
import { Permission } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/customers")({ component: CustomersPage });

function CustomersPage() {
  const { can } = useSide();
  return can(Permission.CustomersRead) ? (
    <Customers />
  ) : (
    <Notice tone="warning">Your role does not include customers.</Notice>
  );
}
