// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { CustomerPage } from "../../components/customers/CustomerPage.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/customers_/$customerId")({ component: OneCustomer });

function OneCustomer() {
  const { customerId } = Route.useParams();
  const me = useCurrentUser().data;
  return can(me, Permission.CustomersRead) ? (
    <CustomerPage
      key={customerId}
      id={customerId}
      canManage={can(me, Permission.CustomersManage)}
      canManagePeople={can(me, Permission.PeopleManage)}
      canManagePrograms={can(me, Permission.ProgramsManage)}
      canManageProjects={can(me, Permission.ProjectsManage)}
      canManageBrands={can(me, Permission.BrandsManage)}
      myId={me?.user?.id}
    />
  ) : (
    <Notice tone="warning">Your role does not include customers.</Notice>
  );
}
