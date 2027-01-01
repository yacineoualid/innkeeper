// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type SetAside as Aside, MailboxService, SetAsideReason } from "@innkeeper/api";
import { Badge, Button, EmptyState, Field, Notice } from "@innkeeper/ui";
import { keepPreviousData } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { MailX } from "lucide-react";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { saveFile } from "../../lib/saveFile.ts";
import { useAction } from "../domains/useAction.ts";

const reasons: Record<SetAsideReason, string> = {
  [SetAsideReason.UNSPECIFIED]: "",
  [SetAsideReason.SPAM]: "Marked as spam",
  [SetAsideReason.MANY]: "Very many at once",
  [SetAsideReason.BROKEN]: "Cannot be read",
};

/** Emails that are in no ticket, and whom the host refuses. */
export function SetAside({ canAnswer }: { canAnswer: boolean }) {
  const [page, setPage] = useState(0);
  const { data, error, refetch } = useQuery(
    MailboxService.method.listSetAside,
    { page },
    { refetchInterval: 60_000, placeholderData: keepPreviousData },
  );
  const refused = useQuery(MailboxService.method.listRefusedSenders, {});
  const changed = async () => {
    await Promise.all([refetch(), refused.refetch()]);
  };
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data) return <p className="text-fg-muted">Loading…</p>;
  return (
    <div className="flex flex-col gap-4">
      <p className="text-sm text-fg-muted">
        These emails are in no ticket, and nobody was answered. They are deleted after 30 days.
      </p>
      {data.emails.length === 0 ? (
        <EmptyState icon={<MailX size={28} />} title="Nothing was set aside">
          What the server of a mailbox takes for spam shows here, and what comes when very many
          write at once.
        </EmptyState>
      ) : (
        <ul aria-label="Set aside" className="divide-y divide-line">
          {data.emails.map((e) => (
            <Item key={e.id} email={e} canAnswer={canAnswer} onChange={changed} />
          ))}
        </ul>
      )}
      {(page > 0 || data.more) && (
        <div className="flex flex-wrap gap-3">
          <Button disabled={page === 0} onClick={() => setPage(page - 1)}>
            Later ones
          </Button>
          <Button disabled={!data.more} onClick={() => setPage(page + 1)}>
            Earlier ones
          </Button>
        </div>
      )}
      <Refused
        senders={refused.data?.senders.map((s) => s.sender) ?? []}
        canAnswer={canAnswer}
        onChange={changed}
      />
    </div>
  );
}

function Item({
  email: e,
  canAnswer,
  onChange,
}: {
  email: Aside;
  canAnswer: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(MailboxService, useTransport());
  const navigate = useNavigate();
  const { busy, error, run } = useAction(onChange);
  const from = e.sender || "Nobody knows who";
  const name = e.subject || "Without a subject";
  return (
    <li className="flex flex-col gap-1.5 py-3 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium break-words">{name}</span>{" "}
        <Badge tone="warning">{reasons[e.reason]}</Badge>
      </div>
      <p className="break-words text-fg-muted">
        {[
          e.name && e.name !== e.sender ? `${e.name}, ${from}` : from,
          !e.sure && e.sender && "not sure whether it is from them",
          formatTime(e.cameAt),
        ]
          .filter(Boolean)
          .join(", ")}
      </p>
      {e.text && <p className="line-clamp-3 break-words">{e.text}</p>}
      {!e.here && (
        <p className="text-fg-muted">There was no room for it here. It is only in the mailbox.</p>
      )}
      <div className="flex flex-wrap gap-3">
        {canAnswer && e.sender && e.here && (
          <Button
            size="sm"
            busy={busy === "take"}
            aria-label={`Make a ticket of it: ${name}`}
            onClick={() => {
              let ticketId = "";
              void run(
                "take",
                async () => {
                  ticketId = (await client.takeInEmail({ id: e.id })).ticketId;
                },
                () => navigate({ to: "/console/support/$ticketId", params: { ticketId } }),
              );
            }}
          >
            Make a ticket of it
          </Button>
        )}
        {e.here && (
          <Button
            size="sm"
            busy={busy === "save"}
            aria-label={`Save the whole email: ${name}`}
            onClick={() =>
              void run(
                "save",
                async () => {
                  const { email } = await client.readWholeEmail({ emailId: e.id });
                  saveFile("email.eml", "application/octet-stream", email);
                },
                async () => undefined,
              )
            }
          >
            Save the whole email
          </Button>
        )}
        {canAnswer && e.sender && (
          <Button
            size="sm"
            busy={busy === "refuse"}
            aria-label={`Refuse this sender: ${e.sender}`}
            onClick={() => void run("refuse", () => client.refuseSender({ sender: e.sender }))}
          >
            Refuse this sender
          </Button>
        )}
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
    </li>
  );
}

function Refused({
  senders,
  canAnswer,
  onChange,
}: {
  senders: string[];
  canAnswer: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(MailboxService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const [sender, setSender] = useState("");
  if (senders.length === 0 && !canAnswer) return null;
  return (
    <section className="flex flex-col gap-3 border-t border-line pt-4">
      <h3 className="font-medium">Whom you refuse</h3>
      <p className="text-sm text-fg-muted">
        Nothing is taken in from them, and they are not told. A domain counts with all below it.
      </p>
      {senders.length > 0 && (
        <ul aria-label="Whom you refuse" className="divide-y divide-line text-sm">
          {senders.map((s) => (
            <li key={s} className="flex flex-wrap items-center justify-between gap-2 py-2">
              <span className="break-all">{s}</span>
              {canAnswer && (
                <Button
                  size="sm"
                  busy={busy === s}
                  aria-label={`Refuse no more: ${s}`}
                  onClick={() => void run(s, () => client.acceptSender({ sender: s }))}
                >
                  Refuse no more
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      {canAnswer && (
        <form
          aria-label="Refuse somebody"
          onSubmit={(event: FormEvent) => {
            event.preventDefault();
            void run("add", () => client.refuseSender({ sender })).then((ok) => {
              if (ok) setSender("");
            });
          }}
          className="grid items-end gap-3 sm:grid-cols-[1fr_auto]"
        >
          <Field
            label="An address or a domain"
            required
            autoComplete="off"
            value={sender}
            onChange={(e) => setSender(e.target.value)}
          />
          <Button type="submit" busy={busy === "add"}>
            Refuse
          </Button>
        </form>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </section>
  );
}
