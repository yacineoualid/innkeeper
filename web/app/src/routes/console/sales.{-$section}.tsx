// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { Sales } from "../../components/sales/Sales.tsx";

/** One route for all sections, so that going from one to another keeps the page. */
export const Route = createFileRoute("/console/sales/{-$section}")({
  component: SalesRoute,
  // Emails about the sales of one firm of several lead to its pages.
  validateSearch: (search): { firm?: string } =>
    typeof search.firm === "string" ? { firm: search.firm } : {},
});

function SalesRoute() {
  const { section } = Route.useParams();
  const { firm } = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <Sales
      section={section}
      firm={firm}
      onFirm={() => void navigate({ search: {}, replace: true })}
    />
  );
}
