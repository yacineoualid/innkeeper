// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate, timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Currency,
  type InvoiceDetails,
  type InvoiceLine,
  InvoiceService,
  ProductKind,
  SellerService,
  type Subscription,
  SubscriptionService,
} from "@innkeeper/api";
import { Button, Checkbox, Field, Notice, SelectField, TextArea } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { dayOf, dayText } from "../../lib/billing.ts";
import { errorMessage } from "../../lib/errors.ts";
import { amountExample, decimalText, parseAmount } from "../../lib/money.ts";
import { paysText } from "../../lib/sales.ts";

/** A line as the form has it. */
interface LineDraft {
  key: number;
  description: string;
  quantity: string;
  price: string;
  taxIncluded: boolean;
  byHand: boolean;
  from: string;
  to: string;
  subscriptionId: string;
}

let keys = 0;
const empty = (): LineDraft => ({
  key: ++keys,
  description: "",
  quantity: "1",
  price: "",
  taxIncluded: true,
  byHand: false,
  from: "",
  to: "",
  subscriptionId: "",
});

function draftOf(l: InvoiceLine): LineDraft {
  return {
    key: ++keys,
    description: l.description,
    quantity: String(l.quantity),
    price: l.price ? decimalText(l.price.units, l.price.decimals ?? 2) : "",
    taxIncluded: l.taxIncluded,
    byHand: l.byHand,
    from: l.from ? dayText(timestampDate(l.from)) : "",
    to: l.to ? dayText(timestampDate(l.to)) : "",
    subscriptionId: l.subscriptionId,
  };
}

/** Something that the customer has, as a line at the price that they pay. */
function lineFor(s: Subscription): LineDraft {
  const price = s.agreed ?? s.price?.amount;
  return {
    ...empty(),
    description: s.projectName ? `${s.productName} (${s.projectName})` : s.productName,
    price: price ? decimalText(price.units, price.decimals ?? 2) : "",
    taxIncluded: s.price?.taxIncluded ?? true,
    byHand: s.kind === ProductKind.OTHER,
    subscriptionId: s.id,
  };
}

/** A form that writes a bill, or changes one that was not issued yet (ADR-0047). */
export function DraftForm({
  customerId,
  draft,
  onDone,
  onCancel,
}: {
  customerId: string;
  /** The draft to change; undefined for a new one. */
  draft?: InvoiceDetails;
  onDone: (saved: InvoiceDetails) => Promise<unknown>;
  onCancel: () => void;
}) {
  const transport = useTransport();
  const theirs = useQuery(SubscriptionService.method.listSubscriptions, { customerId });
  const seller = useQuery(SellerService.method.readSeller).data?.seller;
  const currencies = useQuery(SellerService.method.listCurrencies).data?.currencies ?? [];
  const [chosen, setChosen] = useState(draft?.invoice?.gross?.currency ?? "");
  const [lines, setLines] = useState<LineDraft[]>(() =>
    draft ? draft.lines.map(draftOf) : [empty()],
  );
  const [note, setNote] = useState(draft?.note ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const has = theirs.data?.subscriptions.filter((s) => !s.endedAt && s.price) ?? [];
  // A customer pays in one currency for all that they have. A bill for something else can be
  // in another one.
  const theirCurrency = has[0]?.price?.amount?.currency;
  const isTheirs = lines.some((l) => l.subscriptionId) && theirCurrency !== undefined;
  const currency = (isTheirs && theirCurrency) || chosen || theirCurrency || seller?.currency || "";
  const known: Currency | undefined = currencies.find((c) => c.code === currency);
  const change = (key: number, by: Partial<LineDraft>) =>
    setLines((all) => all.map((l) => (l.key === key ? { ...l, ...by } : l)));

  async function save(event: FormEvent) {
    event.preventDefault();
    if (!known) return setError("Choose a currency.");
    const wanted = [];
    for (const [i, l] of lines.entries()) {
      const units = parseAmount(l.price, known.decimals);
      if (units === undefined) {
        return setError(`Line ${i + 1}: enter a price such as ${amountExample(known)}.`);
      }
      const quantity = Number(l.quantity);
      if (!Number.isInteger(quantity) || quantity < 1) {
        return setError(`Line ${i + 1}: enter how many, as a whole number.`);
      }
      const [from, to] = [dayOf(l.from), dayOf(l.to)];
      wanted.push({
        description: l.description,
        quantity,
        price: { units, currency, decimals: known.decimals },
        taxIncluded: l.taxIncluded,
        byHand: l.byHand,
        from: from && timestampFromDate(from),
        to: to && timestampFromDate(to),
        subscriptionId: l.subscriptionId,
      });
    }
    setBusy(true);
    setError(undefined);
    try {
      const { details } = await createClient(InvoiceService, transport).saveDraft({
        customerId,
        invoiceId: draft?.invoice?.id ?? "",
        lines: wanted,
        note,
      });
      if (details) await onDone(details);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form
      onSubmit={save}
      noValidate
      aria-label={draft ? "Change the draft" : "New bill"}
      className="flex flex-col gap-4 rounded-md border border-line p-3"
    >
      <div className="grid grid-cols-1 items-start gap-3 sm:grid-cols-2">
        {has.length > 0 && (
          <SelectField
            label="Add what they have"
            value=""
            onChange={(e) => {
              const s = has.find((s) => s.id === e.target.value);
              if (!s) return;
              // The first empty line is the place for it.
              setLines((all) => [
                ...all.filter((l) => l.description || l.price || l.subscriptionId),
                lineFor(s),
              ]);
            }}
          >
            <option value="" disabled>
              Choose…
            </option>
            {has.map((s) => (
              <option key={s.id} value={s.id}>
                {s.projectName ? `${s.productName} (${s.projectName})` : s.productName},{" "}
                {paysText(s)}
              </option>
            ))}
          </SelectField>
        )}
        <SelectField
          label="Currency"
          value={currency}
          disabled={isTheirs}
          onChange={(e) => setChosen(e.target.value)}
        >
          <option value="" disabled>
            Choose…
          </option>
          {currencies.map((c) => (
            <option key={c.code} value={c.code}>
              {c.code} – {c.name}
            </option>
          ))}
        </SelectField>
      </div>
      {lines.map((l, i) => (
        <fieldset
          key={l.key}
          aria-label={`Line ${i + 1}`}
          className="flex flex-col gap-3 rounded-md border border-line p-3"
        >
          <Field
            label="What it is for"
            maxLength={500}
            value={l.description}
            onChange={(e) => change(l.key, { description: e.target.value })}
          />
          <div className="grid grid-cols-1 items-start gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <Field
              label="How many"
              inputMode="numeric"
              value={l.quantity}
              onChange={(e) => change(l.key, { quantity: e.target.value })}
            />
            <Field
              label={`Price of one in ${currency}`}
              inputMode="decimal"
              autoComplete="off"
              value={l.price}
              onChange={(e) => change(l.key, { price: e.target.value })}
            />
            <Field
              label="First day"
              hint="If it is for some time."
              type="date"
              value={l.from}
              onChange={(e) => change(l.key, { from: e.target.value })}
            />
            <Field
              label="Last day"
              type="date"
              value={l.to}
              onChange={(e) => change(l.key, { to: e.target.value })}
            />
          </div>
          <div className="flex flex-wrap items-center gap-x-6 gap-y-2">
            <Checkbox
              label="Tax is in the price"
              checked={l.taxIncluded}
              onChange={(e) => change(l.key, { taxIncluded: e.target.checked })}
            />
            <Checkbox
              label="Work by people"
              checked={l.byHand}
              onChange={(e) => change(l.key, { byHand: e.target.checked })}
            />
            {lines.length > 1 && (
              <Button
                aria-label={`Take line ${i + 1} away`}
                onClick={() => setLines((all) => all.filter((o) => o.key !== l.key))}
              >
                Take away
              </Button>
            )}
          </div>
        </fieldset>
      ))}
      <div>
        <Button onClick={() => setLines((all) => [...all, empty()])}>Add a line</Button>
      </div>
      <TextArea
        label="Note"
        hint="For the customer to read. May be empty."
        rows={2}
        maxLength={1000}
        value={note}
        onChange={(e) => setNote(e.target.value)}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Save the draft
        </Button>
        <Button onClick={onCancel} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
