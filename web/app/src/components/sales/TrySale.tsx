// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  Period,
  type Product,
  ProductService,
  type ReadTaxesResponse,
  Shelf,
  TaxService,
  type TryTaxResponse,
} from "@innkeeper/api";
import { Button, Card, Checkbox, ChoiceGroup, Field, Notice, SelectField } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { countries } from "../../lib/countries.ts";
import { errorMessage } from "../../lib/errors.ts";
import { moneyText, parseAmount } from "../../lib/money.ts";
import { buyersToTry, cautionText, onTop, plusTax, taxText } from "../../lib/taxes.ts";

const another = "another";

/** What is tried: something that is on sale, paid by the month if there is that. */
function somethingOf(products: readonly Product[] | undefined) {
  const sale = (products ?? []).filter((p) => p.shelf === Shelf.ON_SALE && p.prices.length > 0);
  // The one in the middle stands for the others better than the smallest.
  const product = sale[Math.floor((sale.length - 1) / 2)];
  const price = product?.prices.find((p) => p.period === Period.MONTH) ?? product?.prices[0];
  return product && price?.amount
    ? {
        name: product.name,
        amount: price.amount,
        taxIncluded: price.taxIncluded,
        byHand: product.byHand,
      }
    : {
        name: "something for €10.00",
        amount: { units: 1000n, currency: "EUR", decimals: 2 },
        taxIncluded: true,
        byHand: false,
      };
}

/** Who would pay which tax, without a sale: with a click for the usual buyers, and for anybody else. */
export function TrySale({ taxes }: { taxes: ReadTaxesResponse }) {
  const buyers = buyersToTry(taxes);
  const products = useQuery(ProductService.method.listProducts, {}, { retry: false });
  const [chosen, setChosen] = useState(buyers[1]?.id ?? another);
  const buyer = buyers.find((b) => b.id === chosen);
  const sells = somethingOf(products.data?.products);
  const tried = useQuery(
    TaxService.method.tryTax,
    {
      country: buyer?.country,
      firm: buyer?.firm,
      proven: buyer?.firm,
      byHand: sells.byHand,
      amount: sells.amount,
      taxIncluded: sells.taxIncluded,
    },
    { enabled: !!buyer && !products.isPending, retry: false },
  );
  return (
    <Card title="Try a sale" description="Who would pay which tax. Nothing is sold by this.">
      <div className="flex flex-col gap-4">
        {buyer && (
          <p className="text-base">
            {buyer.who} buys {sells.name}.
          </p>
        )}
        <ChoiceGroup
          legend="Who buys"
          hideLegend
          name="buyer"
          layout="chips"
          value={chosen}
          onChange={setChosen}
          choices={[
            ...buyers.map((b) => ({ value: b.id, label: b.label })),
            { value: another, label: "Somebody else…" },
          ]}
        />
        {chosen === another && <Anybody seller={taxes.country} />}
        {buyer && (
          <div aria-live="polite">
            {tried.error && <Notice tone="danger">{errorMessage(tried.error)}</Notice>}
            {tried.data && <Result result={tried.data} />}
          </div>
        )}
        <p className="text-fg-muted">
          Innkeeper is no tax adviser. Have one look at the cases that matter to you.
        </p>
      </div>
    </Card>
  );
}

/** What they pay, and who gets what of it. */
function Result({ result: { tax, amount } }: { result: TryTaxResponse }) {
  if (!tax || !amount?.gross || !amount.net || !amount.tax) return null;
  const caution = cautionText(tax);
  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-col gap-1 rounded-lg bg-track px-4 py-3">
        <p>
          <span className="sr-only">They pay </span>
          <span className="text-2xl font-semibold tabular-nums">{moneyText(amount.gross)}</span>
          {plusTax(onTop(tax))}
        </p>
        <p>{taxText(tax)}</p>
        {amount.tax.units > 0n && (
          <p className="text-fg-muted">
            {moneyText(amount.net)} are yours, and {moneyText(amount.tax)} the tax office's.
          </p>
        )}
      </div>
      {caution && <Notice tone="warning">{caution}</Notice>}
    </div>
  );
}

/** A buyer with all that matters for the tax. */
function Anybody({ seller }: { seller: string }) {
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

  return (
    <form
      onSubmit={(e) => void run(e)}
      noValidate
      aria-label="Try a sale"
      className="flex flex-col gap-4"
    >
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
      <div className="grid grid-cols-2 items-start gap-3">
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
      </div>
      <Field
        label="Amount in EUR"
        inputMode="decimal"
        autoComplete="off"
        value={amount}
        onChange={(e) => setAmount(e.target.value)}
      />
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
      <div aria-live="polite">{result && <Result result={result} />}</div>
    </form>
  );
}
