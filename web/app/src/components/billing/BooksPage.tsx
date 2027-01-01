// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate, timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  BillingSettingsService,
  BooksService,
  type ForeignTax,
  type ReadFiguresResponse,
  type TaxedSales,
} from "@innkeeper/api";
import {
  Button,
  Card,
  Checkbox,
  Columns,
  Meter,
  Notice,
  PageHead,
  SelectField,
} from "@innkeeper/ui";
import { type ReactNode, useState } from "react";
import { months, quarters, type Span, years } from "../../lib/books.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import { saveFile } from "../../lib/saveFile.ts";
import { countryName, rateText, taxText } from "../../lib/taxes.ts";

/** What the tax office and the bookkeeper want (ADR-0047, decisions 19 to 21). */
export function BooksPage() {
  // Bills have the day it is where the seller is. Their month can begin before that of this computer.
  const { data, error } = useQuery(BillingSettingsService.method.readBillingSettings);
  const now = data?.today && timestampDate(data.today);
  return (
    <div className="flex flex-col gap-5">
      <PageHead title="Books">
        What the tax office wants to know, and what your bookkeeper needs.
      </PageHead>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {now && (
        <Columns
          beside={
            <>
              <Export now={now} />
              <Limit />
            </>
          }
        >
          <Figures now={now} />
        </Columns>
      )}
    </div>
  );
}

function Limit() {
  const { data, error } = useQuery(BooksService.method.readDistanceSales);
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data?.applies || !data.limit) return null;
  const sold = data.thisYear?.units ?? 0n;
  return (
    <Card
      title="Sales to consumers in other countries of the EU"
      description={`Up to ${moneyText(data.limit)} a year, they pay the VAT of your country. After that, they pay that of their own.`}
    >
      <div className="flex flex-col gap-3 text-sm">
        <p>
          This year, you sold for <strong>{data.thisYear && moneyText(data.thisYear)}</strong>{" "}
          without tax, and last year for {data.lastYear && moneyText(data.lastYear)}.
        </p>
        {!data.oneStop && (
          <Meter
            label="Of the limit"
            value={Number(sold)}
            max={Number(data.limit.units)}
            dangerAt={2}
            format={(units) => moneyText({ units: BigInt(units), currency: "EUR", decimals: 2 })}
          />
        )}
        <p className="text-fg-muted">
          {data.oneStop
            ? "They pay the VAT of their own country now. You pass it on through the One-Stop-Shop, with the figures of each quarter."
            : "Innkeeper writes to you once 80% are reached. With the sale that goes over it, consumers pay the VAT of their own country by themselves. Then you need the One-Stop-Shop of your tax office."}
        </p>
        {data.missing.length > 0 && <Missing currencies={data.missing} />}
      </div>
    </Card>
  );
}

function Missing({ currencies }: { currencies: string[] }) {
  return (
    <Notice tone="warning">
      No rate of the European Central Bank is known for {currencies.join(", ")}. What you sold in it
      is not counted here.
    </Notice>
  );
}

function SpanSelect({
  now,
  value,
  onChange,
  withYears = false,
}: {
  now: Date;
  value: string;
  onChange: (id: string) => void;
  withYears?: boolean;
}) {
  const group = (label: string, all: Span[]) => (
    <optgroup label={label}>
      {all.map((s) => (
        <option key={s.id} value={s.id}>
          {s.label}
        </option>
      ))}
    </optgroup>
  );
  return (
    <SelectField label="Time" value={value} onChange={(e) => onChange(e.target.value)}>
      {group("Quarters", quarters(now))}
      {group("Months", months(now))}
      {withYears && group("Years", years(now))}
    </SelectField>
  );
}

/** A time by its two days, which are its name in the list. */
function daysOf(id: string) {
  const [first = "", last = ""] = id.split(" ");
  return {
    first: timestampFromDate(new Date(`${first}T00:00:00Z`)),
    last: timestampFromDate(new Date(`${last}T00:00:00Z`)),
  };
}

/** The quarter before this one: that is the one to report. */
const lastQuarter = (now: Date) => quarters(now)[1]?.id ?? "";

function Figures({ now }: { now: Date }) {
  const [time, setTime] = useState(() => lastQuarter(now));
  const { data, error, isPending } = useQuery(BooksService.method.readFigures, daysOf(time));
  return (
    <Card
      title="Figures for the tax office"
      description="Tax belongs to the day on which a bill was paid, or to the end of what it is for, whichever comes first. Have your tax adviser look at the first ones."
    >
      <div className="flex flex-col gap-5">
        <div className="sm:max-w-72">
          <SpanSelect now={now} value={time} onChange={setTime} />
        </div>
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && <FigureTables figures={data} />}
      </div>
    </Card>
  );
}

function FigureTables({ figures: f }: { figures: ReadFiguresResponse }) {
  const shop = f.foreign.filter((t) => !t.registered);
  const own = [...f.foreign, ...f.corrections].filter((t) => t.registered);
  const corrections = f.corrections.filter((t) => !t.registered);
  return (
    <>
      {f.preliminary && (
        <Notice tone="info">
          These figures are not final: the time is not over, or the rate of its last day is not
          there yet.
        </Notice>
      )}
      {f.missing.length > 0 && <Missing currencies={f.missing} />}
      <Part title="For the One-Stop-Shop" none="Nothing is due to other countries.">
        {shop.length > 0 && <ForeignTable name="For the One-Stop-Shop" rows={shop} />}
      </Part>
      {corrections.length > 0 && (
        <Part title="Corrections of quarters before">
          <ForeignTable name="Corrections" rows={corrections} />
        </Part>
      )}
      {own.length > 0 && (
        <Part title="For countries where you are registered yourself">
          <ForeignTable name="Registered yourself" rows={own} />
        </Part>
      )}
      <Part
        title="Firms in other countries of the EU"
        none="No firm paid without tax."
        hint="For the list that your tax office wants, by VAT number."
      >
        {f.firms.length > 0 && (
          <Table name="Firms" heads={["VAT number", "Name", "Without tax"]}>
            {f.firms.map((x) => (
              <tr key={x.taxNumber} className="border-b border-line">
                <Cell>{x.taxNumber}</Cell>
                <Cell>{x.name}</Cell>
                <Cell end>{x.net && moneyText(x.net)}</Cell>
              </tr>
            ))}
          </Table>
        )}
      </Part>
      <Part
        title="All bills of this time"
        none="No bills."
        hint="By the day that is on them, less what was taken back."
      >
        {f.sales.length > 0 && (
          <Table name="All bills" heads={["Tax", "Papers", "Without tax", "Tax"]}>
            {f.sales.map((x) => (
              <tr key={saleKey(x)} className="border-b border-line">
                <Cell>{x.tax && taxText(x.tax)}</Cell>
                <Cell end>{x.papers}</Cell>
                <Cell end>{x.net && moneyText(x.net)}</Cell>
                <Cell end>{x.amount && moneyText(x.amount)}</Cell>
              </tr>
            ))}
          </Table>
        )}
      </Part>
    </>
  );
}

const saleKey = (x: TaxedSales) =>
  [x.tax?.kind, x.tax?.country, x.tax?.name, x.tax?.rate, x.net?.currency].join(" ");

function Part({
  title,
  hint,
  none,
  children,
}: {
  title: string;
  hint?: string;
  /** What to say if there is nothing. */
  none?: string;
  children: ReactNode;
}) {
  return (
    <section className="flex flex-col gap-2">
      <h3 className="font-medium">{title}</h3>
      {hint && <p className="text-sm text-fg-muted">{hint}</p>}
      {children || <p className="text-sm text-fg-muted">{none}</p>}
    </section>
  );
}

function ForeignTable({ name, rows }: { name: string; rows: ForeignTax[] }) {
  const corrects = rows.some((r) => r.corrects);
  return (
    <Table
      name={name}
      heads={[...(corrects ? ["Quarter from"] : []), "Country", "Rate", "Without tax", "Tax"]}
    >
      {rows.map((r) => (
        <tr key={`${r.country} ${r.rate} ${r.corrects?.seconds}`} className="border-b border-line">
          {corrects && <Cell>{r.corrects && formatDate(r.corrects)}</Cell>}
          <Cell>{countryName(r.country)}</Cell>
          <Cell end>{rateText(r.rate)}</Cell>
          <Cell end>{r.net && moneyText(r.net)}</Cell>
          <Cell end>{r.tax && moneyText(r.tax)}</Cell>
        </tr>
      ))}
    </Table>
  );
}

function Table({ name, heads, children }: { name: string; heads: string[]; children: ReactNode }) {
  return (
    <div className="overflow-x-auto">
      <table aria-label={name} className="w-full text-sm">
        <thead>
          <tr className="border-b border-line text-fg-muted">
            {heads.map((h, i) => (
              <th
                // biome-ignore lint/suspicious/noArrayIndexKey: the columns stay where they are
                key={i}
                scope="col"
                className={`py-2 pe-4 font-medium last:pe-0 ${isNumber(h, i) ? "text-end" : "text-start"}`}
              >
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>{children}</tbody>
      </table>
    </div>
  );
}

const isNumber = (head: string, at: number) =>
  ["Rate", "Without tax", "Papers"].includes(head) || (head === "Tax" && at > 0);

function Cell({ end = false, children }: { end?: boolean; children: ReactNode }) {
  return (
    <td className={`py-2 pe-4 last:pe-0 ${end ? "text-end tabular-nums" : "break-words"}`}>
      {children}
    </td>
  );
}

function Export({ now }: { now: Date }) {
  const transport = useTransport();
  const [time, setTime] = useState(() => lastQuarter(now));
  const [papers, setPapers] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function save() {
    setBusy(true);
    setError(undefined);
    try {
      const parts: Uint8Array[] = [];
      const stream = createClient(BooksService, transport).exportBooks({ ...daysOf(time), papers });
      for await (const { part } of stream) parts.push(part);
      saveFile(`books-${time.replace(" ", "-to-")}.zip`, "application/zip", parts);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card
      title="For your bookkeeper"
      description="An archive with all bills, and all that moved, as tables. Spreadsheets and most programs for bookkeeping read them."
    >
      <div className="flex flex-col gap-4">
        <SpanSelect now={now} value={time} onChange={setTime} withYears />
        <Checkbox
          label="With the papers of all bills"
          checked={papers}
          onChange={(e) => setPapers(e.target.checked)}
        />
        {error && <Notice tone="danger">{error}</Notice>}
        <div>
          <Button busy={busy} onClick={() => void save()}>
            Download
          </Button>
        </div>
      </div>
    </Card>
  );
}
