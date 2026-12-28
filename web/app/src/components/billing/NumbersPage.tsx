// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  type CurrencyNumbers,
  type LeavingWords,
  type Money,
  NumbersService,
  type ReadNumbersResponse,
} from "@innkeeper/api";
import { Card, ColumnChart, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import {
  isNothing,
  lateText,
  leavingWays,
  monthShort,
  monthText,
  shareText,
  yearOf,
} from "../../lib/numbers.ts";

/** How the business goes: what comes in, who left, what is open (ADR-0058). */
export function NumbersPage() {
  const { data, error, isPending } = useQuery(NumbersService.method.readNumbers, {});
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (isPending || !data) return <p className="text-fg-muted">Loading…</p>;
  if (data.currencies.length === 0) {
    return (
      <Card title="Numbers">
        <p className="text-sm text-fg-muted">
          Nobody has bought anything yet. Once they have, this page says what comes in each month,
          who left, and what is open.
        </p>
      </Card>
    );
  }
  const several = data.currencies.length > 1;
  return (
    <>
      {data.currencies.map((c) => (
        <section
          key={c.currency}
          aria-label={several ? `In ${c.currency}` : "Numbers"}
          className="flex flex-col gap-6"
        >
          {several && <h2 className="font-semibold text-xl">In {c.currency}</h2>}
          <EachMonth numbers={c} all={data} />
          <Changes numbers={c} />
          <WhoLeft numbers={c} />
          <Products numbers={c} />
          <Owed numbers={c} />
          <BilledAndPaid numbers={c} />
          <ToCome numbers={c} undated={data.undated} />
        </section>
      ))}
      <Words words={data.words} />
    </>
  );
}

const text = (m: Money | undefined) => (m ? moneyText(m) : "–");

/** Amounts in a chart are only drawn and written: nothing is added up from them. */
const asNumber = (m: Money | undefined) => (m ? Number(m.units) : undefined);

function writer(c: CurrencyNumbers) {
  const decimals = c.monthly?.decimals ?? 2;
  return (units: number) =>
    moneyText({ units: BigInt(Math.round(units)), currency: c.currency, decimals });
}

function EachMonth({ numbers: c, all }: { numbers: CurrencyNumbers; all: ReadNumbersResponse }) {
  return (
    <Card
      title="What comes in again each month"
      description="What customers pay again and again, without tax. A year counts as a twelfth of its price, and what is paid once does not count."
    >
      <div className="flex flex-col gap-5">
        <dl className="flex flex-wrap gap-x-10 gap-y-4">
          <Fact name="Now" big>
            {text(c.monthly)}
          </Fact>
          <Fact name="Customers">{c.customers}</Fact>
          <Fact name="Of it ends soon">{text(c.ending)}</Fact>
          <Fact name="Of it is suspended, not paid">{text(c.unpaid)}</Fact>
        </dl>
        <ColumnChart
          title="The last twelve months"
          description={
            all.knownSince
              ? "How it was at the end of each month. This month is as it is now."
              : "Innkeeper writes this down each night, so the months before now are not known."
          }
          head="Month"
          name="Each month"
          columns={c.months.map((m) => ({
            label: monthText(m.month),
            short: monthShort(m.month),
            value: asNumber(m.monthly),
          }))}
          format={writer(c)}
        />
      </div>
    </Card>
  );
}

function Fact({ name, big, children }: { name: string; big?: boolean; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-0.5">
      <dt className="text-fg-muted text-sm">{name}</dt>
      <dd className={`font-semibold tabular-nums ${big ? "text-3xl" : "text-xl"}`}>{children}</dd>
    </div>
  );
}

function Changes({ numbers: c }: { numbers: CurrencyNumbers }) {
  const months = c.months.filter((m) => m.change).toReversed();
  if (months.length === 0) return null;
  return (
    <Card
      title="What changed"
      description="From one month to the next. The five parts are the whole change together."
    >
      <Table
        name="What changed"
        heads={["Month", "New", "Back again", "Pay more", "Pay less", "Left", "Customers"]}
      >
        {months.map(({ month, change, customers }) => (
          <tr key={String(month?.seconds)} className="border-line border-b">
            <Head>{monthText(month)}</Head>
            <Cell>{withCount(change?.fromNew, change?.customersNew)}</Cell>
            <Cell>{withCount(change?.fromBack, change?.customersBack)}</Cell>
            <Cell>{withCount(change?.fromMore)}</Cell>
            <Cell>{withCount(change?.fromLess)}</Cell>
            <Cell>{withCount(change?.fromLeft, change?.customersLeft)}</Cell>
            <Cell>{customers}</Cell>
          </tr>
        ))}
      </Table>
    </Card>
  );
}

function withCount(m: Money | undefined, count = 0) {
  if (isNothing(m) && count === 0) return "–";
  return count > 0 ? `${text(m)} (${count})` : text(m);
}

function WhoLeft({ numbers: c }: { numbers: CurrencyNumbers }) {
  const year = yearOf(c);
  if (!c.months.some((m) => m.change)) return null;
  return (
    <Card
      title="Who left"
      description="Customers with nothing any more, in the last twelve months."
    >
      {c.lost.length === 0 ? (
        <p className="text-fg-muted text-sm">Nobody left.</p>
      ) : (
        <div className="flex flex-col gap-4">
          <p className="text-sm">
            {year.left} left, and {year.came} came. At the beginning there were {year.before}.
          </p>
          <Table name="How they left" heads={["How", "Customers", "They paid each month"]}>
            {c.lost.map((l) => (
              <tr key={l.way} className="border-line border-b">
                <Head>{leavingWays[l.way]}</Head>
                <Cell>{l.customers}</Cell>
                <Cell>{text(l.monthly)}</Cell>
              </tr>
            ))}
          </Table>
        </div>
      )}
    </Card>
  );
}

function Products({ numbers: c }: { numbers: CurrencyNumbers }) {
  if (c.products.length === 0) return null;
  return (
    <Card title="What each product brings" description="As it is now, without tax.">
      <Table
        name="What each product brings"
        heads={["Product", "How often", "Each month", "Share"]}
      >
        {c.products.map((p) => (
          <tr key={p.productId} className="border-line border-b">
            <Head>{p.name}</Head>
            <Cell>{p.times}</Cell>
            <Cell>{text(p.monthly)}</Cell>
            <Cell>{shareText(Number(p.monthly?.units ?? 0n), Number(c.monthly?.units ?? 0n))}</Cell>
          </tr>
        ))}
      </Table>
    </Card>
  );
}

function Owed({ numbers: c }: { numbers: CurrencyNumbers }) {
  return (
    <Card
      title="What customers owe"
      description={c.owed.length === 0 ? undefined : "With tax, by how late it is."}
    >
      {c.owed.length === 0 ? (
        <p className="text-fg-muted text-sm">Every bill is paid.</p>
      ) : (
        <div className="flex flex-col gap-3">
          <Table name="What customers owe" heads={["", "Bills", "Customers", "Owed"]}>
            {c.owed.map((o) => (
              <tr key={o.lateFrom} className="border-line border-b">
                <Head>{lateText(o.lateFrom)}</Head>
                <Cell>{o.bills}</Cell>
                <Cell>{o.customers}</Cell>
                <Cell>{text(o.owed)}</Cell>
              </tr>
            ))}
          </Table>
          <p className="text-sm">
            <Link
              to="/console/sales/{-$section}"
              params={{ section: "not-paid" }}
              className="underline underline-offset-4"
            >
              Which bills are late
            </Link>
          </p>
        </div>
      )}
    </Card>
  );
}

function BilledAndPaid({ numbers: c }: { numbers: CurrencyNumbers }) {
  return (
    <Card
      title="Billed, and come in"
      description="What bills were for is without tax. What moved is with tax: to your bank, your cash box and the payment service, and from them back to customers."
    >
      <Table
        name="Billed, and come in"
        heads={["Month", "Billed", "Credited", "Came in", "Went back", "The payment service kept"]}
      >
        {c.months.toReversed().map((m) => (
          <tr key={String(m.month?.seconds)} className="border-line border-b">
            <Head>{monthText(m.month)}</Head>
            <Cell>{withCount(m.billed)}</Cell>
            <Cell>{withCount(m.credited)}</Cell>
            <Cell>{withCount(m.received)}</Cell>
            <Cell>{withCount(m.returned)}</Cell>
            <Cell>{withCount(m.fees)}</Cell>
          </tr>
        ))}
      </Table>
    </Card>
  );
}

function ToCome({ numbers: c, undated }: { numbers: CurrencyNumbers; undated: number }) {
  return (
    <Card
      title="What is to come"
      description="The bills of the next twelve months if everybody stays, without tax. What ends on a day that is known is not in it, nor what is suspended as it is not paid."
    >
      <ColumnChart
        title="Bills to come"
        description="The first month is what is left of this one."
        head="Month"
        name="Without tax"
        columns={c.toCome.map((m) => ({
          label: monthText(m.month),
          short: monthShort(m.month),
          value: asNumber(m.net),
        }))}
        format={writer(c)}
      />
      {undated > 0 && (
        <p className="pt-3 text-fg-muted text-sm">
          {undated === 1
            ? "One thing has no day from which it is billed, so it is not in this."
            : `${undated} things have no day from which they are billed, so they are not in this.`}{" "}
          <Link
            to="/console/sales/{-$section}"
            params={{ section: "renewals" }}
            className="underline underline-offset-4"
          >
            Enter the days
          </Link>
        </p>
      )}
    </Card>
  );
}

function Words({ words }: { words: LeavingWords[] }) {
  if (words.length === 0) return null;
  return (
    <Card
      title="What they wrote"
      description="When they ended something, in the last twelve months, the newest first."
    >
      <ul aria-label="What they wrote" className="divide-y divide-line text-sm">
        {words.map((w) => (
          <li
            key={`${w.at?.seconds} ${w.customerId} ${w.product}`}
            className="flex flex-col gap-1 py-3 first:pt-0 last:pb-0"
          >
            <p className="whitespace-pre-wrap break-words">{w.words}</p>
            <p className="text-fg-muted">
              {w.customerId ? (
                <Link
                  to="/console/customers/$customerId"
                  params={{ customerId: w.customerId }}
                  className="underline underline-offset-4"
                >
                  {w.customerName}
                </Link>
              ) : (
                w.customerName
              )}
              {w.product && `, ${w.product}`},{" "}
              <span title={formatTime(w.at)}>{w.at && formatDate(w.at)}</span>
            </p>
          </li>
        ))}
      </ul>
    </Card>
  );
}

/** A table whose first column has names, and whose others have numbers. */
function Table({ name, heads, children }: { name: string; heads: string[]; children: ReactNode }) {
  return (
    <section
      aria-label={`${name}, table`}
      // biome-ignore lint/a11y/noNoninteractiveTabindex: a part that scrolls must be reachable by keyboard
      tabIndex={0}
      className="overflow-x-auto"
    >
      <table aria-label={name} className="w-full text-sm">
        <thead>
          <tr className="border-line border-b text-fg-muted">
            {heads.map((h, i) => (
              <th
                key={h}
                scope="col"
                className={`py-2 pe-4 font-medium last:pe-0 ${i > 0 ? "text-end" : "text-start"}`}
              >
                {h || <span className="sr-only">How late</span>}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>{children}</tbody>
      </table>
    </section>
  );
}

function Head({ children }: { children: ReactNode }) {
  return (
    <th scope="row" className="py-2 pe-4 text-start font-normal">
      {children}
    </th>
  );
}

function Cell({ children }: { children: ReactNode }) {
  return (
    <td className="whitespace-nowrap py-2 pe-4 text-end tabular-nums last:pe-0">{children}</td>
  );
}
