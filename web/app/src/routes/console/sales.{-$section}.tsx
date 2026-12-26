// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { SalesPage } from "../../components/sales/SalesPage.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

/** One route for all sections, so that going from one to another keeps the page. */
export const Route = createFileRoute("/console/sales/{-$section}")({ component: Sales });

function Sales() {
  const { section } = Route.useParams();
  const me = useCurrentUser().data;
  return can(me, Permission.SalesRead) ? (
    <SalesPage section={section} canManage={can(me, Permission.SalesManage)} />
  ) : (
    <Notice tone="warning">Your role does not include sales.</Notice>
  );
}
