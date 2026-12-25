// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { CustomerList } from "../../components/customers/CustomerList.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/customers")({ component: CustomersPage });

function CustomersPage() {
  const me = useCurrentUser().data;
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Customers</h1>
        <p className="text-fg-muted">
          Each customer has projects, and people who sign in to the Customer panel and see these
          projects, and nothing of the others or of your servers.
        </p>
      </div>
      {can(me, Permission.CustomersRead) ? (
        <CustomerList canManage={can(me, Permission.CustomersManage)} />
      ) : (
        <Notice tone="warning">Your role does not include customers.</Notice>
      )}
    </div>
  );
}
