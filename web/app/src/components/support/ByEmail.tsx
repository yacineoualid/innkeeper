// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  CustomerService,
  DeskService,
  MailboxService,
  type ReadTicketResponse,
  TicketFileState,
  type TicketMessage,
} from "@innkeeper/api";
import { Button, Card, Field, Notice, SelectField } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { saveFile } from "../../lib/saveFile.ts";
import { useAction } from "../domains/useAction.ts";

/** What the staff should know of a message that came by email. */
export function ByEmail({
  message: m,
  data,
  canAnswer,
  onChange,
}: {
  message: TicketMessage;
  data: ReadTicketResponse;
  canAnswer: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const { busy, error, run } = useAction(onChange);
  if (!m.sender) return null;
  const hidden = m.hidden && !!data.ticket?.customerId;
  const missing = m.leftOut.length > 0;
  const harmful = m.files.some((f) => f.state === TicketFileState.HARMFUL);
  const outsider = !data.people.some((p) => p.email.toLowerCase() === m.sender);
  return (
    <div className="flex flex-col items-start gap-2">
      {m.sure === false && (
        <p className="text-warning-fg">
          We do not know whether this is from {m.sender}: no provider vouches for it, and an address
          is easy to make up.
        </p>
      )}
      {hidden && (
        <p className="text-warning-fg">
          The customer does not see this.{" "}
          {outsider && `${m.sender} takes no part in this ticket, and gets no answer.`}
        </p>
      )}
      {m.tooLarge && (
        <p className="text-fg-muted">
          This email was too large to be taken in. The whole of it is only in the mailbox.
        </p>
      )}
      {m.whole && (missing || harmful) && (
        <p className={harmful ? "text-danger-fg" : "text-fg-muted"}>
          The whole email still has what is missing here. Open nothing that you did not expect.
        </p>
      )}
      {m.quoted && (
        <details className="w-full">
          <summary className="cursor-pointer text-fg-muted">
            What it repeats, or a signature
          </summary>
          <p className="mt-2 border-s-2 border-line ps-3 whitespace-pre-line break-words text-fg-muted">
            {m.quoted}
          </p>
        </details>
      )}
      <div className="flex flex-wrap gap-3">
        {hidden && canAnswer && (
          <Button
            size="sm"
            busy={busy === "add"}
            onClick={() =>
              void run("add", () =>
                createClient(DeskService, transport).addTicketWriter({
                  id: data.ticket?.id,
                  address: m.sender,
                }),
              )
            }
          >
            {outsider ? "Have them take part" : "Show it to the customer"}
          </Button>
        )}
        {m.whole && (
          <Button
            size="sm"
            busy={busy === "save"}
            onClick={() =>
              void run(
                "save",
                async () => {
                  const { email } = await createClient(MailboxService, transport).readWholeEmail({
                    messageId: m.id,
                  });
                  saveFile(`${data.ticket?.number}.eml`, "application/octet-stream", email);
                },
                async () => undefined,
              )
            }
          >
            Save the whole email
          </Button>
        )}
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

/** Whose a ticket is that came by email, for the staff to say. */
export function WhoseIsIt({
  data,
  onChange,
}: {
  data: ReadTicketResponse;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(DeskService, useTransport());
  const customers = useQuery(CustomerService.method.listCustomers).data?.customers ?? [];
  const { busy, error, run } = useAction(onChange);
  const [customer, setCustomer] = useState("");
  const say = (customerId: string) =>
    void run(customerId, () => client.setTicketCustomer({ id: data.ticket?.id, customerId }));
  return (
    <Card
      title="Whose is it?"
      description="Once you say so, this customer's owners read all of the ticket. Before, nobody does but you."
    >
      <div className="flex flex-col gap-4 text-sm">
        {data.guesses.map((g) => (
          <div key={g.customerId} className="flex flex-wrap items-center gap-3">
            <p className="break-words">
              {g.address} is the address of {g.person}, who is with {g.customerName}.
            </p>
            <Button
              size="sm"
              busy={busy === g.customerId}
              aria-label={`It is theirs: ${g.customerName}`}
              onClick={() => say(g.customerId)}
            >
              It is theirs
            </Button>
          </div>
        ))}
        {data.ticket?.unsure && (
          <Notice tone="warning">
            Make sure first that it is them, such as with a call to a number that you know. Whoever
            wants to get into an account writes with its owner's address.
          </Notice>
        )}
        <form
          aria-label="Whose is it?"
          onSubmit={(e: FormEvent) => {
            e.preventDefault();
            if (customer) say(customer);
          }}
          className="grid items-end gap-3 sm:grid-cols-[1fr_auto]"
        >
          <SelectField
            label="Another customer"
            value={customer}
            onChange={(e) => setCustomer(e.target.value)}
          >
            <option value="" disabled>
              Choose…
            </option>
            {customers.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </SelectField>
          <Button type="submit" disabled={!customer} busy={!!busy && busy === customer}>
            It is this one's
          </Button>
        </form>
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}

/** To which addresses without an account the answers go. */
export function Writers({
  data,
  onChange,
}: {
  data: ReadTicketResponse;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(DeskService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const [adds, setAdds] = useState(false);
  const [address, setAddress] = useState("");
  const id = data.ticket?.id;
  const outside = data.people.filter((p) => p.outside);
  return (
    <div className="flex flex-col gap-3 text-sm">
      {outside.length > 0 && (
        <ul aria-label="Addresses without an account" className="flex flex-col gap-2">
          {outside.map((p) => (
            <li key={p.email} className="flex flex-wrap items-center gap-3">
              <span className="break-all">{p.name ? `${p.name}, ${p.email}` : p.email}</span>
              <Button
                size="sm"
                busy={busy === p.email}
                aria-label={`Write to them no more: ${p.email}`}
                onClick={() =>
                  void run(p.email, () => client.removeTicketWriter({ id, address: p.email }))
                }
              >
                Write to them no more
              </Button>
            </li>
          ))}
        </ul>
      )}
      {adds ? (
        <form
          aria-label="Add an address"
          onSubmit={(e: FormEvent) => {
            e.preventDefault();
            void run("add", () => client.addTicketWriter({ id, address })).then((ok) => {
              if (!ok) return;
              setAdds(false);
              setAddress("");
            });
          }}
          className="grid items-end gap-3 sm:grid-cols-[1fr_auto_auto]"
        >
          <Field
            label="Address"
            type="email"
            required
            autoComplete="off"
            value={address}
            onChange={(e) => setAddress(e.target.value)}
          />
          <Button type="submit" busy={busy === "add"}>
            Add it
          </Button>
          <Button onClick={() => setAdds(false)}>Cancel</Button>
        </form>
      ) : (
        <div>
          <Button onClick={() => setAdds(true)}>Answer to somebody else, too…</Button>
        </div>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}
