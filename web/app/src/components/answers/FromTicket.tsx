// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { DeskService, PageSubject, TicketMessageKind } from "@innkeeper/api";
import { Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { errorMessage } from "../../lib/errors.ts";
import { PageForm } from "./PageForm.tsx";

/** An answer in a ticket that others need, too. */
export interface TicketAnswer {
  ticket: string;
  message: string;
}

/**
 * A new page that begins with an answer of the staff's. What the customer wrote is not in it, and neither
 * is their subject (ADR-0055, decision 7).
 */
export function FromTicket({
  from,
  onClose,
  onChange,
}: {
  from: TicketAnswer;
  onClose: () => Promise<unknown>;
  onChange: () => Promise<unknown>;
}) {
  const { data, error } = useQuery(DeskService.method.readTicket, { id: from.ticket });
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data?.ticket) return <p className="text-fg-muted">Loading…</p>;
  const answer = data.messages.find(
    (m) => m.id === from.message && m.kind === TicketMessageKind.STAFF,
  );
  if (!answer) return <Notice tone="danger">There is no such answer in this ticket.</Notice>;
  return (
    <div className="flex flex-col gap-4">
      <Notice tone="warning" title="Everybody will be able to read this">
        <p>
          It was the answer in{" "}
          <Link
            to="/console/support/$ticketId"
            params={{ ticketId: from.ticket }}
            className="underline underline-offset-4"
          >
            {data.ticket.number}
          </Link>
          . Take out names, addresses, and what is true for this customer only.
        </p>
      </Notice>
      <PageForm
        begun={{ language: "en", subject: PageSubject.SITES, text: answer.text }}
        onClose={onClose}
        onChange={onChange}
      />
    </div>
  );
}
