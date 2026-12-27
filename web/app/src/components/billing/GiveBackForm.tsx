// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Money, PaymentService } from "@innkeeper/api";
import { Button, Field, Notice, SelectField } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { newKey } from "../../lib/billing.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import { decimalText, moneyText, parseAmount } from "../../lib/money.ts";
import { wayName } from "../../lib/ways.ts";
import { MoneyForm } from "./MoneyForm.tsx";

const SELF = "self";

/** Pays a customer's credit out: to where a payment came from, or by hand (ADR-0049). */
export function GiveBackForm({
  customerId,
  credit,
  onDone,
  onCancel,
}: {
  customerId: string;
  /** What they have. */
  credit: Money;
  onDone: () => Promise<unknown>;
  onCancel: () => void;
}) {
  const transport = useTransport();
  const { data, error, isPending } = useQuery(PaymentService.method.listGiveBacks, { customerId });
  const [chosen, setChosen] = useState<string>();
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (isPending) return <p className="text-fg-muted">Loading…</p>;
  const payments = data.payments.filter((p) => p.left?.currency === credit.currency);
  const byHand = (
    <MoneyForm
      customerId={customerId}
      kind="refund"
      credit={credit}
      onDone={onDone}
      onCancel={onCancel}
    />
  );
  const [first] = payments;
  if (!first) return byHand;
  const where = chosen ?? first.id;
  const payment = payments.find((p) => p.id === where);
  return (
    <div className="flex flex-col gap-3">
      <SelectField
        label="Where the money goes"
        value={where}
        onChange={(e) => setChosen(e.target.value)}
      >
        {payments.map((p) => (
          <option key={p.id} value={p.id}>
            {p.way ? `Back to their ${wayName(p.way)}` : "Back to where it came from"}:{" "}
            {p.left && moneyText(p.left)} of {p.invoiceNumber}
            {p.paidAt && `, paid on ${formatDate(p.paidAt)}`}
          </option>
        ))}
        <option value={SELF}>I send it myself, by transfer or in cash</option>
      </SelectField>
      {payment ? (
        <OnlineForm
          key={payment.id}
          most={leastOf(credit, payment.left ?? credit)}
          send={(amount, key) =>
            createClient(PaymentService, transport).giveBack({
              customerId,
              paymentId: payment.id,
              amount,
              key,
            })
          }
          onDone={onDone}
          onCancel={onCancel}
        />
      ) : (
        byHand
      )}
    </div>
  );
}

const leastOf = (a: Money, b: Money) => (a.units < b.units ? a : b);

function OnlineForm({
  most,
  send,
  onDone,
  onCancel,
}: {
  most: Money;
  send: (
    amount: Pick<Money, "units" | "currency" | "decimals">,
    key: string,
  ) => Promise<{ later: boolean }>;
  onDone: () => Promise<unknown>;
  onCancel: () => void;
}) {
  const decimals = most.decimals ?? 2;
  // The same for as long as the form is open: what is sent twice goes back once.
  const [key, setKey] = useState(newKey);
  const [amount, setAmount] = useState(() => decimalText(most.units, decimals));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [later, setLater] = useState(false);

  async function save(event: FormEvent) {
    event.preventDefault();
    const units = parseAmount(amount, decimals);
    if (!units) return setError("Enter an amount above zero.");
    setBusy(true);
    setError(undefined);
    try {
      const res = await send({ units, currency: most.currency, decimals }, key);
      if (res.later) return setLater(true);
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
      setKey(newKey()); // nothing went, so the next try is another one
    } finally {
      setBusy(false);
    }
  }

  if (later) {
    return (
      <Notice tone="warning" title="Stripe did not answer">
        <div className="flex flex-col items-start gap-3">
          <p>The money has left their credit. Innkeeper asks Stripe again by itself.</p>
          <Button onClick={() => void onDone()}>Close</Button>
        </div>
      </Notice>
    );
  }
  return (
    <form
      onSubmit={save}
      noValidate
      aria-label="Give money back"
      className="flex flex-col gap-4 rounded-md border border-line p-3"
    >
      <p className="text-sm">
        Stripe sends it. It takes some days until the customer sees it. You do not get the fee for
        the payment back.
      </p>
      <Field
        label={`Amount in ${most.currency}`}
        hint={`Up to ${moneyText(most)}.`}
        inputMode="decimal"
        autoComplete="off"
        className="sm:max-w-60"
        value={amount}
        onChange={(e) => setAmount(e.target.value)}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Give it back
        </Button>
        <Button onClick={onCancel} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
