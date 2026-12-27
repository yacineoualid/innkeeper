// SPDX-License-Identifier: AGPL-3.0-only

import { timestampFromDate, timestampMs } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type ReadTaxesResponse,
  type TaxRate,
  TaxService,
  TaxStatus,
  type TryTaxResponse,
} from "@innkeeper/api";
import { Button, Card, Checkbox, ChoiceGroup, Field, Notice, SelectField } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { countries } from "../../lib/countries.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import { moneyText, parseAmount } from "../../lib/money.ts";
import {
  cautionText,
  countryName,
  onTop,
  parseRate,
  plusTax,
  rateText,
  taxStatuses,
  taxText,
} from "../../lib/taxes.ts";
import { BuyersInUsa } from "./BuyersInUsa.tsx";

/** How sales are taxed: how the seller stands, a sale to try, and the rates (ADR-0046). */
export function TaxesPage({ canManage }: { canManage: boolean }) {
  const { data, error, isPending, refetch } = useQuery(TaxService.method.readTaxes);
  const [saved, setSaved] = useState(false);
  if (error) return <Notice tone="warning">{errorMessage(error)}</Notice>;
  if (isPending || !data) return <p className="text-fg-muted">Loading…</p>;
  const updated = data.settings?.updatedAt;
  return (
    <>
      <Card
        title="You and the tax office"
        description={`You sell from ${countryName(data.country)}. What you say here holds for what is billed from now on.`}
      >
        <Settings
          // Once saved, it begins anew with what the server made of it.
          key={updated ? timestampMs(updated) : 0}
          taxes={data}
          canManage={canManage}
          saved={saved}
          onSaved={async (now) => {
            setSaved(now);
            if (now) await refetch();
          }}
        />
      </Card>
      <BuyersInUsa canManage={canManage} />
      <Card
        title="Try a sale"
        description="Who would pay which tax. Nothing is sold by this. Innkeeper is no tax adviser: have one look at the cases that matter to you."
      >
        <Try seller={data.country} />
      </Card>
      <Card
        title="Your own rates"
        description="They go before those that come with Innkeeper: for countries that it does not know, and for what changed since the release."
      >
        <OwnRates rates={data.rates} canManage={canManage} onChange={refetch} />
      </Card>
      <Card title="Rates that come with Innkeeper">
        <details>
          <summary className="cursor-pointer text-sm font-medium">
            The standard rates of Europe
          </summary>
          <Known rates={data.known} />
        </details>
      </Card>
    </>
  );
}

function Settings({
  taxes,
  canManage,
  saved,
  onSaved,
}: {
  taxes: ReadTaxesResponse;
  canManage: boolean;
  /** It is as somebody saved it just now. */
  saved: boolean;
  onSaved: (now: boolean) => Promise<unknown>;
}) {
  const transport = useTransport();
  const was = taxes.settings;
  const [status, setStatus] = useState<TaxStatus>(was?.status || TaxStatus.REGISTERED);
  const [oneStop, setOneStop] = useState(was?.oneStop ?? false);
  const [elsewhere, setElsewhere] = useState<string[]>(was?.elsewhere ?? []);
  const [note, setNote] = useState(was?.updatedAt ? was.note : taxes.usualNote);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  /** Has a change take back that it was saved. */
  function changed<T>(set: (value: T) => void) {
    return (value: T) => {
      if (saved) void onSaved(false);
      set(value);
    };
  }

  async function save(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      const settings = {
        status,
        oneStop,
        elsewhere,
        note: status === TaxStatus.SMALL ? note : "",
      };
      await createClient(TaxService, transport).saveTaxes({ settings });
      await onSaved(true);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={save} noValidate aria-label="You and the tax office">
      <fieldset disabled={!canManage} className="flex flex-col gap-5">
        <legend className="sr-only">You and the tax office</legend>
        {!was?.updatedAt && (
          <Notice tone="info">
            Nobody said this yet. Until then, sales are taxed as those of somebody who is registered
            at home.
          </Notice>
        )}
        <ChoiceGroup
          legend="How you stand at home"
          name="tax-status"
          layout="grid"
          choices={taxStatuses}
          value={status}
          onChange={changed(setStatus)}
        />
        {status === TaxStatus.SMALL && (
          <Field
            label="What your invoices say about it"
            hint={
              taxes.usualNote
                ? "The law wants a sentence like this. Its words change, so look it up."
                : "The law of your country says what has to be there."
            }
            maxLength={300}
            value={note}
            onChange={(e) => changed(setNote)(e.target.value)}
          />
        )}
        <Checkbox
          label="I am in the One-Stop-Shop of the EU"
          hint={
            taxes.inEu
              ? "Consumers in other EU countries pay the tax of their country. Without it, they pay yours, which is right up to 10,000 euros of such sales a year. A small enterprise should ask before it registers: it is no longer let off there."
              : "Consumers in the EU pay the tax of their country, from the first sale on."
          }
          checked={oneStop}
          onChange={(e) => changed(setOneStop)(e.target.checked)}
        />
        <div className="flex flex-col gap-2">
          <SelectField
            label="Other countries where you are registered"
            hint="Such as the United Kingdom, Switzerland or Norway. Consumers there pay that country's tax."
            value=""
            onChange={(e) => changed(setElsewhere)([...elsewhere, e.target.value].sort())}
          >
            <option value="" disabled>
              Add a country…
            </option>
            {countries
              .filter((c) => c.code !== taxes.country && !elsewhere.includes(c.code))
              .map((c) => (
                <option key={c.code} value={c.code}>
                  {c.name}
                </option>
              ))}
          </SelectField>
          {elsewhere.length > 0 && (
            <ul aria-label="Where you are registered" className="flex flex-wrap gap-2">
              {elsewhere.map((c) => (
                <li
                  key={c}
                  className="flex items-center gap-2 rounded-md border border-line px-2 py-1 text-sm"
                >
                  {countryName(c)}
                  {canManage && (
                    <button
                      type="button"
                      aria-label={`Take ${countryName(c)} away`}
                      className="font-medium underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
                      onClick={() => changed(setElsewhere)(elsewhere.filter((o) => o !== c))}
                    >
                      Remove
                    </button>
                  )}
                </li>
              ))}
            </ul>
          )}
        </div>
        {error && <Notice tone="danger">{error}</Notice>}
        {saved && <Notice tone="success">Saved.</Notice>}
        {canManage && (
          <div>
            <Button type="submit" variant="primary" busy={busy}>
              Save
            </Button>
          </div>
        )}
      </fieldset>
    </form>
  );
}

function Try({ seller }: { seller: string }) {
  const transport = useTransport();
  const [country, setCountry] = useState(seller);
  const [postcode, setPostcode] = useState("");
  const [region, setRegion] = useState("");
  const [firm, setFirm] = useState(false);
  const [proven, setProven] = useState(true);
  const [byHand, setByHand] = useState(false);
  const [amount, setAmount] = useState("5.00");
  const [taxIncluded, setTaxIncluded] = useState(true);
  const [result, setResult] = useState<TryTaxResponse>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function run(event: FormEvent) {
    event.preventDefault();
    const units = parseAmount(amount, 2);
    if (units === undefined) return setError("Enter an amount such as 5.99.");
    setBusy(true);
    setError(undefined);
    try {
      setResult(
        await createClient(TaxService, transport).tryTax({
          country,
          region,
          postcode,
          firm,
          proven: firm && proven,
          byHand,
          amount: { units, currency: "EUR" },
          taxIncluded,
        }),
      );
    } catch (e) {
      setResult(undefined);
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const caution = result?.tax && cautionText(result.tax);
  return (
    <form onSubmit={run} noValidate aria-label="Try a sale" className="flex flex-col gap-4">
      <div className="grid grid-cols-1 items-start gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <SelectField
          label="Buyer's country"
          value={country}
          onChange={(e) => setCountry(e.target.value)}
        >
          {countries.map((c) => (
            <option key={c.code} value={c.code}>
              {c.name}
            </option>
          ))}
        </SelectField>
        <Field
          label="Postcode"
          hint="It matters on some islands."
          value={postcode}
          onChange={(e) => setPostcode(e.target.value)}
        />
        <Field
          label="State or province"
          hint="For rates of your own."
          value={region}
          onChange={(e) => setRegion(e.target.value)}
        />
        <Field
          label="Amount in EUR"
          inputMode="decimal"
          autoComplete="off"
          value={amount}
          onChange={(e) => setAmount(e.target.value)}
        />
      </div>
      <div className="flex flex-col gap-2">
        <Checkbox
          label="Tax is in the amount"
          checked={taxIncluded}
          onChange={(e) => setTaxIncluded(e.target.checked)}
        />
        <Checkbox
          label="The buyer is a firm"
          checked={firm}
          onChange={(e) => setFirm(e.target.checked)}
        />
        {firm && (
          <Checkbox
            label="Its VAT number is good"
            checked={proven}
            onChange={(e) => setProven(e.target.checked)}
          />
        )}
        <Checkbox
          label="It is work by people, such as moving a site"
          checked={byHand}
          onChange={(e) => setByHand(e.target.checked)}
        />
      </div>
      <div>
        <Button type="submit" busy={busy}>
          Try it
        </Button>
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
      <div aria-live="polite">
        {result?.tax && result.amount?.gross && result.amount.net && result.amount.tax && (
          <div className="flex flex-col gap-3">
            <p>
              <strong>
                They pay {moneyText(result.amount.gross)}
                {plusTax(onTop(result.tax))}.
              </strong>{" "}
              {taxText(result.tax)}
              {result.amount.tax.units > 0n &&
                ` ${moneyText(result.amount.net)} are yours, and ${moneyText(result.amount.tax)} the tax office's.`}
            </p>
            {caution && <Notice tone="warning">{caution}</Notice>}
          </div>
        )}
      </div>
    </form>
  );
}

/** Where a rate holds, for people. */
const placeOf = (r: TaxRate) =>
  r.region ? `${r.region}, ${countryName(r.country)}` : countryName(r.country);

function OwnRates({
  rates,
  canManage,
  onChange,
}: {
  rates: TaxRate[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();

  async function remove(id: string) {
    setBusy(id);
    setError(undefined);
    try {
      await createClient(TaxService, transport).removeTaxRate({ id });
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      await onChange();
      setBusy(undefined);
    }
  }

  return (
    <div className="flex flex-col gap-4">
      {rates.length === 0 && <p className="text-sm text-fg-muted">None.</p>}
      {rates.length > 0 && (
        <ul aria-label="Your own rates" className="divide-y divide-line">
          {rates.map((r) => (
            <li key={r.id} className="flex flex-wrap items-center justify-between gap-3 py-2">
              <span className="text-sm">
                <strong>{placeOf(r)}</strong>: {rateText(r.rate)} {r.name}
                {r.holdsFrom && `, from ${formatDate(r.holdsFrom)} on`}
                {r.firms ? "" : ", for consumers only"}
              </span>
              {canManage && (
                <Button
                  aria-label={`Remove the rate of ${placeOf(r)}`}
                  busy={busy === r.id}
                  disabled={busy !== undefined}
                  onClick={() => void remove(r.id)}
                >
                  Remove
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      {canManage && <AddRate key={rates.length} onDone={onChange} />}
    </div>
  );
}

function AddRate({ onDone }: { onDone: () => Promise<unknown> }) {
  const transport = useTransport();
  const [country, setCountry] = useState("");
  const [region, setRegion] = useState("");
  const [name, setName] = useState("VAT");
  const [rate, setRate] = useState("");
  const [from, setFrom] = useState("");
  const [firms, setFirms] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function add(event: FormEvent) {
    event.preventDefault();
    const value = parseRate(rate);
    if (value === undefined) return setError("Enter the rate in percent, such as 25.5.");
    setBusy(true);
    setError(undefined);
    try {
      await createClient(TaxService, transport).addTaxRate({
        rate: {
          country,
          region,
          name,
          rate: value,
          firms,
          holdsFrom: from ? timestampFromDate(new Date(`${from}T00:00:00Z`)) : undefined,
        },
      });
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form
      onSubmit={add}
      noValidate
      aria-label="New rate"
      className="flex flex-col gap-4 rounded-md border border-line p-3"
    >
      <h3 className="text-sm font-medium">New rate</h3>
      <div className="grid grid-cols-1 items-start gap-3 sm:grid-cols-2 lg:grid-cols-3">
        <SelectField label="Country" value={country} onChange={(e) => setCountry(e.target.value)}>
          <option value="" disabled>
            Choose…
          </option>
          {countries.map((c) => (
            <option key={c.code} value={c.code}>
              {c.name}
            </option>
          ))}
        </SelectField>
        <Field
          label="State or province"
          hint="Empty for the whole country."
          value={region}
          onChange={(e) => setRegion(e.target.value)}
        />
        <Field
          label="What it is called"
          hint="Such as VAT, GST or Sales tax."
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
        <Field
          label="Rate in percent"
          inputMode="decimal"
          autoComplete="off"
          value={rate}
          onChange={(e) => setRate(e.target.value)}
        />
        <Field
          label="Holds from"
          hint="Empty for today."
          type="date"
          value={from}
          onChange={(e) => setFrom(e.target.value)}
        />
      </div>
      <Checkbox
        label="Firms pay it, too"
        checked={firms}
        onChange={(e) => setFirms(e.target.checked)}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div>
        <Button type="submit" busy={busy}>
          Add rate
        </Button>
      </div>
    </form>
  );
}

/** All rates that come with the release: the last of each country, and what it was before. */
function Known({ rates }: { rates: TaxRate[] }) {
  const byName = [...new Set(rates.map((r) => r.country))]
    .map((code) => ({
      code,
      name: countryName(code),
      rates: rates.filter((r) => r.country === code),
    }))
    .sort((a, b) => a.name.localeCompare(b.name, "en"));
  return (
    <ul aria-label="The standard rates of Europe" className="mt-3 columns-1 text-sm sm:columns-2">
      {byName.map((c) => (
        <li key={c.code} className="break-inside-avoid py-1">
          {c.name}:{" "}
          {c.rates
            .map((r, i) =>
              i === 0 || !r.holdsFrom
                ? rateText(r.rate)
                : `from ${formatDate(r.holdsFrom)} on ${rateText(r.rate)}`,
            )
            .join(", ")}
        </li>
      ))}
    </ul>
  );
}
