// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { OrderService, type Unwelcome, UnwelcomeKind } from "@innkeeper/api";
import { Button, Card, Checkbox, Field, Notice, SelectField } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";

const kinds: Record<UnwelcomeKind, string> = {
  [UnwelcomeKind.UNSPECIFIED]: "",
  [UnwelcomeKind.EMAIL]: "Email address",
  [UnwelcomeKind.DOMAIN]: "All email addresses at a domain",
  [UnwelcomeKind.NETWORK]: "Address or network on the internet",
  [UnwelcomeKind.CARD]: "Card",
};

/** Those from whom the shop takes nothing (ADR-0052, decision 7). */
export function UnwelcomeList({ canManage }: { canManage: boolean }) {
  const { data, error, refetch } = useQuery(OrderService.method.listUnwelcome);
  const [adding, setAdding] = useState(false);
  const all = data?.unwelcome ?? [];
  return (
    <Card
      title="From whom you take nothing"
      description="They cannot order in the shop. With a card, that shows only once they have paid: then the order waits for you."
    >
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {data && all.length === 0 && (
        <p className="text-sm text-fg-muted">
          Nobody is on the list. When you refuse an order, you can put them there.
        </p>
      )}
      {all.length > 0 && (
        <ul aria-label="From whom you take nothing" className="divide-y divide-line">
          {all.map((u) => (
            <Item key={u.id} unwelcome={u} canManage={canManage} onChange={refetch} />
          ))}
        </ul>
      )}
      {canManage &&
        data &&
        (adding ? (
          <Add
            onDone={async () => {
              setAdding(false);
              await refetch();
            }}
            onCancel={() => setAdding(false)}
          />
        ) : (
          <div className="pt-3">
            <Button onClick={() => setAdding(true)}>Add somebody…</Button>
          </div>
        ))}
    </Card>
  );
}

function Item({
  unwelcome: u,
  canManage,
  onChange,
}: {
  unwelcome: Unwelcome;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  // Nobody knows a card by the name that the payment service has for it.
  const what =
    u.kind === UnwelcomeKind.CARD ? `The card of the order ${u.orderNumber || "?"}` : u.value;

  async function remove() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(OrderService, transport).removeUnwelcome({ id: u.id });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <li className="flex items-start justify-between gap-3 py-3">
      <div className="flex min-w-0 flex-col gap-1 text-sm">
        <p className="text-base font-medium break-all">{what}</p>
        <p className="text-fg-muted">
          {u.kind !== UnwelcomeKind.CARD && `${kinds[u.kind]} · `}
          {u.endsAt ? `until ${formatDate(u.endsAt)}` : "for good"}
          {u.createdBy && ` · added by ${u.createdBy}`}
          {u.orderNumber && u.kind !== UnwelcomeKind.CARD && ` with the order ${u.orderNumber}`}
        </p>
        {u.reason && <p className="break-words">{u.reason}</p>}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
      {canManage && (
        <Button size="sm" aria-label={`Take off ${what}`} busy={busy} onClick={() => void remove()}>
          Take off
        </Button>
      )}
    </li>
  );
}

const examples: Partial<Record<UnwelcomeKind, string>> = {
  [UnwelcomeKind.EMAIL]: "Such as mallory@example.com",
  [UnwelcomeKind.DOMAIN]: "Such as example.com",
  [UnwelcomeKind.NETWORK]: "Such as 203.0.113.7, or 203.0.113.0/24",
};

function Add({ onDone, onCancel }: { onDone: () => Promise<unknown>; onCancel: () => void }) {
  const transport = useTransport();
  const [kind, setKind] = useState(UnwelcomeKind.EMAIL);
  const [value, setValue] = useState("");
  const [reason, setReason] = useState("");
  const [forGood, setForGood] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function add(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      await createClient(OrderService, transport).addUnwelcome({ kind, value, reason, forGood });
      await onDone();
    } catch (x) {
      setError(errorMessage(x));
      setBusy(false);
    }
  }

  return (
    <form
      aria-label="Add somebody from whom you take nothing"
      className="flex flex-col gap-4 pt-3"
      onSubmit={(e) => void add(e)}
    >
      <SelectField
        label="What you know of them"
        value={kind}
        onChange={(e) => setKind(Number(e.target.value))}
      >
        {[UnwelcomeKind.EMAIL, UnwelcomeKind.DOMAIN, UnwelcomeKind.NETWORK].map((k) => (
          <option key={k} value={k}>
            {kinds[k]}
          </option>
        ))}
      </SelectField>
      <Field
        label={kinds[kind]}
        hint={examples[kind]}
        value={value}
        required
        onChange={(e) => setValue(e.target.value)}
      />
      <Field
        label="Why"
        hint="For you and your staff."
        value={reason}
        maxLength={300}
        onChange={(e) => setReason(e.target.value)}
      />
      <Checkbox
        label="For good, and not for a year"
        checked={forGood}
        onChange={(e) => setForGood(e.target.checked)}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-3">
        <Button type="submit" variant="primary" busy={busy}>
          Add
        </Button>
        <Button disabled={busy} onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
