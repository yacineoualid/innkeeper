// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Order, OrderService, UnwelcomeKind } from "@innkeeper/api";
import { Button, Card, Checkbox, Field, Notice } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";

/** Orders that are paid, and that somebody of the staff has to say yes to (ADR-0052). */
export function OrdersToDecide({
  orders,
  canManage,
  onChange,
}: {
  orders: Order[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const [done, setDone] = useState("");
  if (orders.length === 0 && !done) return null;
  return (
    <Card
      title="Orders that wait for you"
      description="They are paid, and nothing was made yet. Whoever ordered knows that somebody looks at it, and not why."
    >
      {done && <Notice tone="success">{done}</Notice>}
      {orders.length > 0 && (
        <ul aria-label="Orders that wait for you" className="divide-y divide-line">
          {orders.map((o) => (
            <Waiting
              key={o.id}
              order={o}
              canManage={canManage}
              onDone={async (text) => {
                setDone(text);
                await onChange();
              }}
            />
          ))}
        </ul>
      )}
    </Card>
  );
}

const byWhat: Record<UnwelcomeKind, string> = {
  [UnwelcomeKind.UNSPECIFIED]: "",
  [UnwelcomeKind.EMAIL]: "with this email address",
  [UnwelcomeKind.CARD]: "with this card",
  [UnwelcomeKind.NETWORK]: "from this internet connection",
  [UnwelcomeKind.DOMAIN]: "with any email address at its domain",
};

function Waiting({
  order: o,
  canManage,
  onDone,
}: {
  order: Order;
  canManage: boolean;
  onDone: (text: string) => Promise<unknown>;
}) {
  const orders = createClient(OrderService, useTransport());
  const [refusing, setRefusing] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function run(work: () => Promise<string>) {
    setBusy(true);
    setError(undefined);
    try {
      await onDone(await work());
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <li className="flex flex-col gap-3 py-4">
      <div className="flex flex-col gap-1 text-sm">
        <p className="text-base font-medium break-words">
          {o.productName} · {o.name}
        </p>
        <p className="break-words text-fg-muted">
          {o.number}
          {o.reviewSince && `, ${formatTime(o.reviewSince)}`}
          {o.gross && ` · ${moneyText(o.gross)}`}
          {o.trial && ", without real money"}
        </p>
        <p className="break-words">
          {o.email}, {o.address}
        </p>
        {o.domain && <p className="break-words">For {o.domain}</p>}
        {o.registers && <p className="break-words">Registers {o.registers}</p>}
      </div>
      <ul className="list-disc pl-5 text-sm">
        {o.signs.map((s) => (
          <li key={s} className="break-words">
            {s}
          </li>
        ))}
      </ul>
      {canManage && !refusing && (
        <div className="flex flex-wrap gap-3">
          <Button
            variant="primary"
            aria-label={`Accept the order ${o.number}`}
            busy={busy}
            onClick={() =>
              void run(async () => {
                await orders.acceptOrder({ id: o.id });
                return `The order ${o.number} is accepted, and goes on as any other.`;
              })
            }
          >
            Accept
          </Button>
          <Button
            aria-label={`Refuse… the order ${o.number}`}
            disabled={busy}
            onClick={() => setRefusing(true)}
          >
            Refuse…
          </Button>
        </div>
      )}
      {refusing && (
        <Refuse
          order={o}
          busy={busy}
          onCancel={() => setRefusing(false)}
          onRefuse={(reason, unwelcome) =>
            void run(async () => {
              const { later } = await orders.refuseOrder({ id: o.id, reason, unwelcome });
              return later
                ? `The order ${o.number} is refused. The money goes back as soon as it is here, or as Stripe answers.`
                : `The order ${o.number} is refused, and the money is on its way back.`;
            })
          }
        />
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      {o.reviewUntil && (
        <p className="text-sm text-fg-muted">
          If nobody does anything, the money goes back by itself on {formatDate(o.reviewUntil)}.
        </p>
      )}
    </li>
  );
}

/** Gives the money back, and takes nothing from them any more if somebody says so. */
function Refuse({
  order: o,
  busy,
  onCancel,
  onRefuse,
}: {
  order: Order;
  busy: boolean;
  onCancel: () => void;
  onRefuse: (reason: string, unwelcome: UnwelcomeKind[]) => void;
}) {
  const [reason, setReason] = useState("");
  const [kinds, setKinds] = useState<UnwelcomeKind[]>([]);
  return (
    <form
      aria-label={`Refuse the order ${o.number}`}
      className="flex flex-col gap-4 rounded-lg border border-line p-4"
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        onRefuse(reason, kinds);
      }}
    >
      <p className="text-sm">
        The money goes back at once. They get an email that says so, and to whom they can write.
      </p>
      <fieldset className="flex flex-col gap-2">
        <legend className="mb-2 text-sm font-medium">
          For a year, take nothing from anybody who orders…
        </legend>
        {o.knownBy.map((k) => (
          <Checkbox
            key={k}
            label={byWhat[k]}
            checked={kinds.includes(k)}
            onChange={(e) =>
              setKinds(e.target.checked ? [...kinds, k] : kinds.filter((x) => x !== k))
            }
          />
        ))}
      </fieldset>
      <Field
        label="Why"
        hint="For you and your staff. They do not read it."
        value={reason}
        maxLength={300}
        onChange={(e) => setReason(e.target.value)}
      />
      <div className="flex flex-wrap gap-3">
        <Button type="submit" variant="danger" busy={busy}>
          Refuse it, and give the money back
        </Button>
        <Button disabled={busy} onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
