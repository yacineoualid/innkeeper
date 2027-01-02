// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";

export const Route = createFileRoute("/console/support/_desk/")({
  // The desk around it shows all there is.
  component: () => null,
  // To write to a customer, about a project.
  validateSearch: (search): { to?: string; about?: string; write?: boolean } => ({
    ...(typeof search.to === "string" && { to: search.to }),
    ...(typeof search.about === "string" && { about: search.about }),
    ...(search.write === true && { write: true }),
  }),
});
