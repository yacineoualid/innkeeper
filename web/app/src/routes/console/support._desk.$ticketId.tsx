// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";

// The desk around it shows all there is, by the address.
export const Route = createFileRoute("/console/support/_desk/$ticketId")({
  component: () => null,
});
