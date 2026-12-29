// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { SalesPage } from "../../components/sales/SalesPage.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

/** One route for all sections, so that going from one to another keeps the page. */
export const Route = createFileRoute("/console/sales/{-$section}")({
  component: Sales,
  // Emails about the sales of one firm of several lead to its pages.
  validateSearch: (search): { firm?: string } =>
    typeof search.firm === "string" ? { firm: search.firm } : {},
});

function Sales() {
  const { section } = Route.useParams();
  const { firm } = Route.useSearch();
  const navigate = Route.useNavigate();
  const me = useCurrentUser().data;
  return can(me, Permission.SalesRead) ? (
    <SalesPage
      section={section}
      firmInAddress={firm}
      onFirm={() => void navigate({ search: {}, replace: true })}
      canManage={can(me, Permission.SalesManage)}
    />
  ) : (
    <Notice tone="warning">Your role does not include sales.</Notice>
  );
}
