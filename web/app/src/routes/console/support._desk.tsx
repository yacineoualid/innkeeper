// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute, useParams, useSearch } from "@tanstack/react-router";
import { Desk } from "../../components/support/Desk.tsx";
import { Permission, useCurrentUser } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/support/_desk")({ component: SupportDesk });

/** The list and one of its tickets are one page: what is set in the list stays as one goes on. */
function SupportDesk() {
  const { can } = useSide();
  const me = useCurrentUser().data;
  const { ticketId } = useParams({ strict: false });
  const { to, about, write } = useSearch({ strict: false });
  if (!can(Permission.SupportRead)) {
    return <Notice tone="warning">Your role does not include tickets.</Notice>;
  }
  return (
    <Desk
      openId={ticketId}
      myId={me?.user?.id}
      writeTo={to || write ? { customerId: to ?? "", projectId: about ?? "" } : undefined}
    />
  );
}
