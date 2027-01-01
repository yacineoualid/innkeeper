// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Brand, MailboxService, type SupportMailbox, TicketTopic } from "@innkeeper/api";
import { Badge, Button, Card, Field, Notice, SelectField } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { topicLabels, topics } from "../../lib/support.ts";
import { useBrands } from "../brands/CustomerBrand.tsx";
import { useAction } from "../domains/useAction.ts";

const every = "every";

/** How long the email with which a mailbox is tried out may take. */
const patience = 10 * 60_000;

/** The mailboxes from which emails become tickets (ADR-0054, decisions 9 and 10). */
export function Mailboxes() {
  const { data, error, refetch } = useQuery(
    MailboxService.method.listSupportMailboxes,
    {},
    {
      // While one is tried out, its state changes by itself.
      refetchInterval: (q) =>
        q.state.data?.mailboxes.some((m) => m.trialSentAt && !m.trialCameAt) ? 5000 : 60_000,
    },
  );
  const [connects, setConnects] = useState(false);
  const [said, setSaid] = useState<string>();
  const brands = useBrands();
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data) return null;
  return (
    <Card
      title="Emails to your support"
      description="Innkeeper looks into these mailboxes once a minute, and makes a ticket of each email. It deletes there what it took in after 30 days."
      actions={!connects && <Button onClick={() => setConnects(true)}>Connect a mailbox…</Button>}
    >
      <div className="flex flex-col gap-4">
        {!data.emails && (
          <Notice tone="warning">
            There is no relay for emails, so nobody would get an answer. Add one in the settings.
          </Notice>
        )}
        {data.mailboxes.length === 0 && !connects && (
          <p className="text-sm text-fg-muted">
            None is connected. Your customers can ask in their panel, and nobody else can.
          </p>
        )}
        {data.mailboxes.length > 0 && (
          <ul aria-label="Mailboxes" className="divide-y divide-line">
            {data.mailboxes.map((m) => (
              <Mailbox
                key={m.id}
                mailbox={m}
                brands={brands}
                emails={data.emails}
                onChange={refetch}
              />
            ))}
          </ul>
        )}
        {said && <Notice tone="success">{said}</Notice>}
        {connects && (
          <Connect
            brands={brands}
            onCancel={() => setConnects(false)}
            onDone={async (before) => {
              setConnects(false);
              setSaid(
                before > 0
                  ? `Connected. ${before === 1 ? "One email was there already, and nothing happens to it." : `${before} emails were there already, and nothing happens to them.`}`
                  : "Connected.",
              );
              await refetch();
            }}
          />
        )}
      </div>
    </Card>
  );
}

/** How it is with a mailbox, in a few words. */
function stateOf(m: SupportMailbox): {
  tone: "danger" | "success" | "warning" | "info";
  label: string;
} {
  if (m.problem) return { tone: "danger", label: "Cannot be read" };
  if (m.trialCameAt) return { tone: "success", label: "Works" };
  if (!m.trialSentAt) return { tone: "info", label: "Not tried out" };
  return Date.now() - timestampDate(m.trialSentAt).getTime() > patience
    ? { tone: "warning", label: "The test did not arrive" }
    : { tone: "info", label: "Being tried out" };
}

/** What a brand is called, for the staff. */
const called = (b?: Brand) => b?.name || "Your own";

function Mailbox({
  mailbox: m,
  brands,
  emails,
  onChange,
}: {
  mailbox: SupportMailbox;
  brands?: Brand[];
  emails: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(MailboxService, useTransport());
  const { busy, error, run } = useAction(onChange);
  const [asked, setAsked] = useState(false);
  const state = stateOf(m);
  return (
    <li className="flex flex-col gap-2 py-3 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium break-all">{m.address}</span>{" "}
        <Badge tone={state.tone}>{state.label}</Badge>
      </div>
      <p className="break-words text-fg-muted">
        {`${topicLabels[m.topic]}, ${m.username} at ${m.host}:${m.port}, last read on ${formatTime(m.visitedAt)}`}
      </p>
      {brands && (
        <p className="break-words text-fg-muted">
          {m.brandId
            ? `For the customers of ${called(brands.find((b) => b.id === m.brandId))}`
            : "For the customers of every brand, who see this address"}
        </p>
      )}
      {m.problem && (
        <Notice tone="danger">
          {m.problem} It is so since {formatTime(m.problemSince)}. Innkeeper goes on trying.
        </Notice>
      )}
      {state.tone === "warning" && (
        <Notice tone="warning">
          Innkeeper has sent an email to this address on {formatTime(m.trialSentAt)}, and it is not
          here. See whether it is in the folder for spam, and whether the address leads to this
          mailbox.
        </Notice>
      )}
      <div className="flex flex-wrap gap-3">
        {emails && (
          <Button
            size="sm"
            busy={busy === "try"}
            aria-label={`Try it out: ${m.address}`}
            onClick={() => void run("try", () => client.trySupportMailbox({ id: m.id }))}
          >
            Try it out
          </Button>
        )}
        {!asked && (
          <Button size="sm" aria-label={`Disconnect… ${m.address}`} onClick={() => setAsked(true)}>
            Disconnect…
          </Button>
        )}
      </div>
      {asked && (
        <Notice tone="warning" title={`Disconnect ${m.address}?`}>
          <p>
            What people write there is in no ticket any more. The tickets stay, the mailbox does,
            too. What was set aside from it is gone here.
          </p>
          <div className="mt-3 flex flex-wrap gap-3">
            <Button
              variant="danger"
              busy={busy === "remove"}
              onClick={() =>
                void run("remove", () => client.disconnectSupportMailbox({ id: m.id }))
              }
            >
              Disconnect it
            </Button>
            <Button onClick={() => setAsked(false)}>Keep it</Button>
          </div>
        </Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </li>
  );
}

function Connect({
  brands,
  onCancel,
  onDone,
}: {
  brands?: Brand[];
  onCancel: () => void;
  onDone: (before: number) => Promise<void>;
}) {
  const client = createClient(MailboxService, useTransport());
  const { busy, error, run } = useAction(async () => undefined);
  const [address, setAddress] = useState("");
  const [topic, setTopic] = useState(TicketTopic.OTHER);
  const [host, setHost] = useState("");
  const [port, setPort] = useState("995");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  // The first one, unless somebody says another; "every" for all.
  const [brand, setBrand] = useState("");
  const connect = (event: FormEvent) => {
    event.preventDefault();
    let before = 0;
    void run(
      "connect",
      async () => {
        const res = await client.connectSupportMailbox({
          address,
          topic,
          host,
          port: Number(port) || 0,
          username,
          password,
          brandId: brand === every ? "" : brand,
          everyBrand: brand === every,
        });
        before = res.before;
      },
      () => onDone(before),
    );
  };
  return (
    <form
      aria-label="Connect a mailbox"
      onSubmit={connect}
      className="flex flex-col gap-4 rounded-lg border border-line p-4"
    >
      <div className="grid items-start gap-4 sm:grid-cols-2">
        <Field
          label="Address"
          type="email"
          required
          autoComplete="off"
          hint="Such as help@example.com. Take one that nobody of your staff uses for themselves."
          value={address}
          onChange={(e) => setAddress(e.target.value)}
        />
        <SelectField
          label="Its tickets are about"
          value={topic}
          onChange={(e) => setTopic(Number(e.target.value) as TicketTopic)}
        >
          {topics.map((t) => (
            <option key={t} value={t}>
              {topicLabels[t]}
            </option>
          ))}
        </SelectField>
        {brands && (
          <SelectField
            label="Whose customers write to it"
            hint="They see its address in what they get from you."
            value={brand}
            onChange={(e) => setBrand(e.target.value)}
          >
            {brands.map((b) => (
              <option key={b.id} value={b.first ? "" : b.id}>
                {called(b)}
              </option>
            ))}
            <option value={every}>Those of every brand</option>
          </SelectField>
        )}
        <Field
          label="Server for POP3"
          required
          autoComplete="off"
          hint="Your provider's instructions for mail programs have it."
          value={host}
          onChange={(e) => setHost(e.target.value)}
        />
        <Field
          label="Port"
          required
          inputMode="numeric"
          autoComplete="off"
          hint="995 at nearly all."
          value={port}
          onChange={(e) => setPort(e.target.value)}
        />
        <Field
          label="User name"
          autoComplete="off"
          hint="Leave it empty if it is the address."
          value={username}
          onChange={(e) => setUsername(e.target.value)}
        />
        <Field
          label="Password"
          type="password"
          required
          autoComplete="new-password"
          hint="At Google, it is an app password. Innkeeper keeps it sealed."
          value={password}
          onChange={(e) => setPassword(e.target.value)}
        />
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-3">
        <Button type="submit" variant="primary" busy={busy === "connect"}>
          Connect
        </Button>
        <Button disabled={busy !== ""} onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
