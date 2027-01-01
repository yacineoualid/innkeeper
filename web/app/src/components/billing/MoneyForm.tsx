// SPDX-License-Identifier: AGPL-3.0-only

import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Invoice, type Money, PaymentMethod, PaymentService } from "@innkeeper/api";
import { Button, Field, Notice, SelectField } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { dayOf, dayText, newKey } from "../../lib/billing.ts";
import { errorMessage } from "../../lib/errors.ts";
import { decimalText, parseAmount } from "../../lib/money.ts";

/** A form that writes down that money came from a customer, or went to them (ADR-0047). */
export function MoneyForm({
  customerId,
  kind,
  invoice,
  credit,
  bare = false,
  onDone,
  onCancel,
}: {
  customerId: string;
  kind: "payment" | "refund";
  /** The bill that a payment is for. Without one, it is for the oldest. */
  invoice?: Invoice;
  /** Of a refund, what they have. Of a payment without a bill, its currency. */
  credit?: Money;
  /** It is alone in a window, and needs no frame. */
  bare?: boolean;
  onDone: () => Promise<unknown>;
  onCancel: () => void;
}) {
  const transport = useTransport();
  const sum = invoice?.owed ?? credit;
  const decimals = sum?.decimals ?? 2;
  const currency = sum?.currency ?? "EUR";
  // The same for as long as the form is open: what is sent twice is there once.
  const [key] = useState(newKey);
  const [amount, setAmount] = useState(() =>
    sum && sum.units > 0n ? decimalText(sum.units, decimals) : "",
  );
  const [method, setMethod] = useState(PaymentMethod.TRANSFER);
  const [on, setOn] = useState(() => dayText(new Date()));
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const payment = kind === "payment";

  async function save(event: FormEvent) {
    event.preventDefault();
    const units = parseAmount(amount, decimals);
    if (!units) return setError("Enter an amount above zero.");
    const day = dayOf(on);
    const when = day && timestampFromDate(day);
    const all = { customerId, amount: { units, currency, decimals }, method, note, key };
    setBusy(true);
    setError(undefined);
    try {
      const client = createClient(PaymentService, transport);
      if (payment) {
        await client.recordPayment({ ...all, receivedOn: when, invoiceId: invoice?.id ?? "" });
      } else {
        await client.recordRefund({ ...all, paidOn: when });
      }
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <form
      onSubmit={save}
      noValidate
      aria-label={payment ? "Write a payment down" : "Pay credit out"}
      className={
        bare ? "flex flex-col gap-4" : "flex flex-col gap-4 rounded-md border border-line p-3"
      }
    >
      <p className="text-sm">
        {payment
          ? `It pays ${invoice ? `${invoice.number} first, and then the oldest bills` : "the oldest bills first"}. What is left is the customer's credit.`
          : "Send them the money yourself. This writes it down."}
      </p>
      <div className="grid grid-cols-1 items-start gap-3 sm:grid-cols-3">
        <Field
          label={`Amount in ${currency}`}
          inputMode="decimal"
          autoComplete="off"
          value={amount}
          onChange={(e) => setAmount(e.target.value)}
        />
        <SelectField label="How" value={method} onChange={(e) => setMethod(Number(e.target.value))}>
          <option value={PaymentMethod.TRANSFER}>Bank transfer</option>
          <option value={PaymentMethod.CASH}>Cash</option>
        </SelectField>
        <Field
          label={payment ? "Day on which it came" : "Day on which it went"}
          type="date"
          value={on}
          onChange={(e) => setOn(e.target.value)}
        />
      </div>
      <Field
        label="Note"
        hint="For your books, such as the text of the transfer. The customer does not see it."
        maxLength={300}
        value={note}
        onChange={(e) => setNote(e.target.value)}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          {payment ? "Write it down" : "Write down that it went"}
        </Button>
        <Button onClick={onCancel} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
