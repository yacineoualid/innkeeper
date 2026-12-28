// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { DeskTicket } from "../../components/support/DeskTicket.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/support/$ticketId")({ component: OneTicket });

function OneTicket() {
  const { ticketId } = Route.useParams();
  const me = useCurrentUser().data;
  return can(me, Permission.SupportRead) ? (
    <DeskTicket
      key={ticketId}
      id={ticketId}
      canAnswer={can(me, Permission.SupportAnswer)}
      canLook={can(me, Permission.CustomersRead)}
      canBill={can(me, Permission.BillingRead)}
      canWrite={can(me, Permission.AnswersManage)}
      myId={me?.user?.id}
    />
  ) : (
    <Notice tone="warning">Your role does not include tickets.</Notice>
  );
}
