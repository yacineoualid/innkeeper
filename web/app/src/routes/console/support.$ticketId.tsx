// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { DeskTicket } from "../../components/support/DeskTicket.tsx";
import { Permission, useCurrentUser } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/support/$ticketId")({ component: OneTicket });

function OneTicket() {
  const { ticketId } = Route.useParams();
  const me = useCurrentUser().data;
  const { can } = useSide();
  return can(Permission.SupportRead) ? (
    <DeskTicket
      key={ticketId}
      id={ticketId}
      canAnswer={can(Permission.SupportAnswer)}
      canLook={can(Permission.CustomersRead)}
      canBill={can(Permission.BillingRead)}
      canWrite={can(Permission.AnswersManage)}
      myId={me?.user?.id}
    />
  ) : (
    <Notice tone="warning">Your role does not include tickets.</Notice>
  );
}
