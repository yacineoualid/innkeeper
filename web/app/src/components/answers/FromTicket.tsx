// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { DeskAiService, DeskService, PageSubject, TicketMessageKind } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { pageLanguages } from "../../lib/answers.ts";
import { errorMessage } from "../../lib/errors.ts";
import { type Fresh, PageForm } from "./PageForm.tsx";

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
  // What a model has made of the answer.
  const [general, setGeneral] = useState<Fresh>();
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
        {general && (
          <p>
            A language model wrote what is here now. Read it before you publish it. Where it says
            [person-1] or the like, somebody stood there who does not belong on a page.
          </p>
        )}
      </Notice>
      {!general && <InGeneral from={from} onPage={setGeneral} />}
      <PageForm
        key={general ? "general" : "answer"}
        begun={general ?? { language: "en", subject: PageSubject.SITES, text: answer.text }}
        onClose={onClose}
        onChange={onChange}
      />
    </div>
  );
}

/** Has a language model put an answer in general terms (ADR-0056, decision 12). */
function InGeneral({ from, onPage }: { from: TicketAnswer; onPage: (page: Fresh) => void }) {
  const client = createClient(DeskAiService, useTransport());
  const desk = useQuery(DeskAiService.method.readDeskAi, {}, { retry: false }).data;
  const [busy, setBusy] = useState("");
  const [error, setError] = useState<string>();
  if (!desk?.on || desk.problem) return null;
  async function run(language: string) {
    setBusy(language);
    setError(undefined);
    try {
      const { title, subject, text } = await client.draftHelpPage({
        ticketId: from.ticket,
        messageId: from.message,
        language,
      });
      onPage({ language, title, subject, text });
    } catch (e) {
      setError(errorMessage(e));
      setBusy("");
    }
  }
  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-3 text-sm">
        A language model can put it in general terms:
        {Object.entries(pageLanguages).map(([code, name]) => (
          <Button
            key={code}
            size="sm"
            busy={busy === code}
            disabled={busy !== "" && busy !== code}
            onClick={() => void run(code)}
          >
            In {name}
          </Button>
        ))}
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}
