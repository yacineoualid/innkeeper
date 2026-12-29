// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { CustomerPage } from "../../components/customers/CustomerPage.tsx";
import { Permission, useCurrentUser } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/customers_/$customerId")({ component: OneCustomer });

function OneCustomer() {
  const { customerId } = Route.useParams();
  const me = useCurrentUser().data;
  const { can } = useSide();
  return can(Permission.CustomersRead) ? (
    <CustomerPage
      key={customerId}
      id={customerId}
      canManage={can(Permission.CustomersManage)}
      canManagePeople={can(Permission.PeopleManage)}
      canManagePrograms={can(Permission.ProgramsManage)}
      canManageProjects={can(Permission.ProjectsManage)}
      canManageBrands={can(Permission.BrandsManage)}
      myId={me?.user?.id}
    />
  ) : (
    <Notice tone="warning">Your role does not include customers.</Notice>
  );
}
