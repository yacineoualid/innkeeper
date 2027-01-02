// SPDX-License-Identifier: AGPL-3.0-only

import { type Currency, Period } from "@innkeeper/api";
import { Button, Field, SelectField } from "@innkeeper/ui";
import { Plus } from "lucide-react";
import { type PriceDraft, periods } from "../../lib/sales.ts";

/** The prices of a product as a form: a row for each currency and period. */
export function PriceFields({
  currencies,
  usual,
  drafts,
  onChange,
}: {
  currencies: Currency[];
  /** The seller's currency, with which the first price begins. */
  usual: string;
  drafts: PriceDraft[];
  onChange: (drafts: PriceDraft[]) => void;
}) {
  const set = (key: number, change: Partial<PriceDraft>) =>
    onChange(drafts.map((d) => (d.key === key ? { ...d, ...change } : d)));
  function add() {
    const last = drafts.at(-1);
    // Most add the same currency for the next period.
    const taken = (period: Period) =>
      drafts.some((d) => d.currency === (last?.currency ?? usual) && d.period === period);
    const period =
      [Period.MONTH, Period.YEAR, ...periods.map((p) => p.value)].find((p) => !taken(p)) ??
      Period.MONTH;
    onChange([
      ...drafts,
      {
        key: Math.max(-1, ...drafts.map((d) => d.key)) + 1,
        currency: last?.currency ?? usual,
        period,
        amount: "",
        setup: "",
        taxIncluded: last?.taxIncluded ?? true,
      },
    ]);
  }
  return (
    <fieldset className="@container flex flex-col gap-3">
      <legend className="mb-2 text-sm font-medium">Prices</legend>
      {drafts.length === 0 && <p className="text-sm text-fg-muted">No prices yet.</p>}
      {drafts.map((d, i) => (
        <fieldset
          key={d.key}
          className="grid items-start gap-3 rounded-md border border-line p-3 @min-[22rem]:grid-cols-2 @min-[52rem]:grid-cols-[minmax(0,1.6fr)_minmax(0,1.4fr)_minmax(0,1fr)_minmax(0,1fr)_minmax(0,1.5fr)_max-content]"
        >
          <legend className="sr-only">Price {i + 1}</legend>
          <SelectField
            label="Currency"
            value={d.currency}
            onChange={(e) => set(d.key, { currency: e.target.value })}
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
          <SelectField
            label="Paid"
            value={d.period}
            onChange={(e) => set(d.key, { period: Number(e.target.value) })}
          >
            {periods.map((p) => (
              <option key={p.value} value={p.value}>
                {p.label}
              </option>
            ))}
          </SelectField>
          <Field
            label="Amount"
            inputMode="decimal"
            autoComplete="off"
            required
            value={d.amount}
            onChange={(e) => set(d.key, { amount: e.target.value })}
          />
          {d.period !== Period.ONCE ? (
            <Field
              label="Setup fee"
              hint="Once. Empty for none."
              inputMode="decimal"
              autoComplete="off"
              value={d.setup}
              onChange={(e) => set(d.key, { setup: e.target.value })}
            />
          ) : (
            <span aria-hidden className="hidden @min-[52rem]:block" />
          )}
          <SelectField
            label="Tax"
            value={d.taxIncluded ? "in" : "on"}
            onChange={(e) => set(d.key, { taxIncluded: e.target.value === "in" })}
          >
            <option value="in">Is in the amount</option>
            <option value="on">Comes on top</option>
          </SelectField>
          <div className="@min-[22rem]:mt-7">
            <Button
              aria-label={`Take away price ${i + 1}`}
              onClick={() => onChange(drafts.filter((o) => o.key !== d.key))}
            >
              Take away
            </Button>
          </div>
        </fieldset>
      ))}
      <div>
        <Button onClick={add}>
          <Plus aria-hidden size={14} />
          Add a price
        </Button>
      </div>
      <p className="text-xs text-fg-muted">
        Each currency has prices of its own: nothing is converted. Consumers usually read prices
        with tax in them, and firms without.
      </p>
    </fieldset>
  );
}
