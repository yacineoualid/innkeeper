// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { HelpTicket } from "../../components/support/HelpTicket.tsx";

export const Route = createFileRoute("/panel/help/$ticketId")({ component: OneTicket });

function OneTicket() {
  const { ticketId } = Route.useParams();
  return <HelpTicket key={ticketId} id={ticketId} />;
}
