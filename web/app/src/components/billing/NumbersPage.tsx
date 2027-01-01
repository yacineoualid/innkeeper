// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  type CurrencyNumbers,
  type LeavingWords,
  type Money,
  NumbersService,
  type ReadNumbersResponse,
} from "@innkeeper/api";
import {
  Button,
  Card,
  ColumnChart,
  Dialog,
  Facts,
  Heading,
  Notice,
  PageHead,
  SegmentedControl,
  Shares,
  textLink,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useRef, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import {
  howItGoes,
  isNothing,
  lastChanged,
  lateText,
  leavingWays,
  monthName,
  monthShort,
  monthText,
  salesTable,
  shareText,
  signedText,
  sinceThen,
  toComeOf,
  yearOf,
} from "../../lib/numbers.ts";
import { Cell, Head, SaveTable, Table } from "../numbers/Table.tsx";

/** How the business goes: what comes in, who left, what is open (ADR-0058, ADR-0084). */
export function NumbersPage() {
  const { data, error, isPending } = useQuery(NumbersService.method.readNumbers, {});
  const all = data?.currencies ?? [];
  const several = all.length > 1;
  const [only] = all;
  return (
    <div className="flex flex-col gap-5">
      <PageHead
        title="Numbers"
        actions={all.length > 0 && <SaveTable name="sales.csv" rows={() => salesTable(all)} />}
      >
        {several
          ? "Each currency for itself: two in one sum would rise and fall with the rate of exchange."
          : only && howItGoes(only)}
      </PageHead>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && all.length === 0 && (
        <p className="text-fg-muted">
          Nobody has bought anything yet. Once they have, this page says what comes in each month,
          who left, and what is open.
        </p>
      )}
      {data &&
        all.map((c) => <Currency key={c.currency} numbers={c} all={data} several={several} />)}
      {data && <Words words={data.words} />}
    </div>
  );
}

/** All in one currency. */
function Currency({
  numbers: c,
  all,
  several,
}: {
  numbers: CurrencyNumbers;
  all: ReadNumbersResponse;
  several: boolean;
}) {
  const [view, setView] = useState<View>("billed");
  const months = useRef<HTMLDivElement>(null);
  return (
    <section aria-label={several ? `In ${c.currency}` : "Numbers"} className="flex flex-col gap-5">
      {several && <h2 className="text-xl font-semibold">In {c.currency}</h2>}
      <EachMonth numbers={c} all={all} />
      {/* Two columns of their own, so that a high card leaves no hole beside it. */}
      <div className="grid items-start gap-5 md:grid-cols-2">
        <div className="flex flex-col gap-5">
          <Changed
            numbers={c}
            onAll={() => {
              setView("changed");
              months.current?.scrollIntoView({ block: "start" });
              months.current?.focus({ preventScroll: true });
            }}
          />
          <Owed numbers={c} />
          <WhoLeft numbers={c} />
        </div>
        <div className="flex flex-col gap-5">
          <Brings numbers={c} />
          <ToCome numbers={c} undated={all.undated} />
        </div>
      </div>
      <div ref={months} tabIndex={-1} className="scroll-mt-4 outline-none">
        <ByMonth numbers={c} view={view} onView={setView} />
      </div>
    </section>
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

/** A link in the head of a card, to all of what it has the most of. */
const All = ({ section, children }: { section?: string; children: ReactNode }) => (
  <Link to="/console/sales/{-$section}" params={{ section }} className={textLink}>
    {children}
  </Link>
);

/** A button that reads as a link, for what opens in a window. */
function Opens({ onClick, children }: { onClick: () => void; children: ReactNode }) {
  return (
    <button type="button" onClick={onClick} className={`${textLink} cursor-pointer`}>
      {children}
    </button>
  );
}

function EachMonth({ numbers: c, all }: { numbers: CurrencyNumbers; all: ReadNumbersResponse }) {
  const since = sinceThen(c);
  return (
    <div className="flex flex-col gap-5 rounded-xl border border-line bg-surface p-5 sm:p-6">
      <div className="flex flex-wrap items-end justify-between gap-x-10 gap-y-4">
        <div className="min-w-0 flex-[1_1_20rem]">
          <Heading className="text-sm text-fg-muted">
            Comes in again each month, without tax
          </Heading>
          <p className="text-4xl font-semibold tracking-tight tabular-nums">{text(c.monthly)}</p>
          {since && <p className="mt-1 text-sm">{since}</p>}
        </div>
        <div className="min-w-56 flex-[0_1_17rem]">
          <Facts
            facts={[
              ["Customers", c.customers],
              ["Of it ends soon", text(c.ending)],
              ["Of it is suspended, not paid", text(c.unpaid)],
            ]}
          />
        </div>
      </div>
      <ColumnChart
        title="The last twelve months"
        description={
          all.knownSince
            ? undefined
            : "Innkeeper writes this down each night, so the months before now are not known."
        }
        head="Month"
        name="Each month"
        toNow
        columns={c.months.map((m) => ({
          label: monthText(m.month),
          short: monthShort(m.month),
          value: asNumber(m.monthly),
        }))}
        format={writer(c)}
      />
      <p className="text-sm text-fg-muted">
        What customers pay again and again. A year counts as a twelfth of its price, and what is
        paid once does not count.
      </p>
    </div>
  );
}

const customers = (n: number) => (n === 1 ? "1 customer" : `${n} customers`);

function Changed({ numbers: c, onAll }: { numbers: CurrencyNumbers; onAll: () => void }) {
  if (!c.months.some((m) => m.change)) return null;
  const last = lastChanged(c);
  const d = last?.change;
  const rows: [string, string, Money | undefined, "good" | "bad" | ""][] = d
    ? [
        ["New", d.customersNew > 0 ? customers(d.customersNew) : "", d.fromNew, "good"],
        ["Back again", d.customersBack > 0 ? customers(d.customersBack) : "", d.fromBack, "good"],
        ["Pay more", "", d.fromMore, "good"],
        ["Pay less", "", d.fromLess, ""],
        ["Left", d.customersLeft > 0 ? customers(d.customersLeft) : "", d.fromLeft, "bad"],
      ]
    : [];
  return (
    <Card
      title={last ? `What changed in ${monthName(last.month)}` : "What changed"}
      actions={<Opens onClick={onAll}>All months</Opens>}
    >
      {!last && <p>Nothing changed in the last twelve months.</p>}
      {last && (
        <ul aria-label="What changed" className="divide-y divide-line">
          {rows
            .filter(([, note, m]) => note || !isNothing(m))
            .map(([name, note, m, tone]) => (
              <li
                key={name}
                className="flex items-baseline justify-between gap-4 py-3 first:pt-0 last:pb-0"
              >
                <span>
                  <span className="font-semibold">{name}</span>
                  {note && <span className="text-fg-muted"> {note}</span>}
                </span>{" "}
                <span
                  className={`font-semibold whitespace-nowrap tabular-nums ${tone === "good" ? "text-success-fg" : tone === "bad" ? "text-danger-fg" : ""}`}
                >
                  {m && signedText(m)}
                </span>
              </li>
            ))}
        </ul>
      )}
    </Card>
  );
}

function withCount(m: Money | undefined, count = 0) {
  if (isNothing(m) && count === 0) return "–";
  return count > 0 ? `${text(m)} (${count})` : text(m);
}

/** So many products have a line of their own. What the others bring is one line. */
const most = 5;

function Brings({ numbers: c }: { numbers: CurrencyNumbers }) {
  if (c.products.length === 0) return null;
  const shown = c.products.length > most ? c.products.slice(0, most - 1) : c.products;
  const others = c.products.slice(shown.length);
  const rest = others.reduce((n, p) => n + (p.monthly?.units ?? 0n), 0n);
  return (
    <Card title="What brings it" actions={<All>All products</All>}>
      <Shares
        label="What brings it"
        shares={[
          ...shown.map((p) => ({
            id: p.productId,
            name: p.name,
            note: `${p.times}, ${shareText(Number(p.monthly?.units ?? 0n), Number(c.monthly?.units ?? 0n))}`,
            value: text(p.monthly),
            size: asNumber(p.monthly) ?? 0,
          })),
          ...(others.length > 0
            ? [
                {
                  id: "others",
                  name: "All else",
                  value: writer(c)(Number(rest)),
                  size: Number(rest),
                },
              ]
            : []),
        ]}
      />
    </Card>
  );
}

function Owed({ numbers: c }: { numbers: CurrencyNumbers }) {
  return (
    <Card
      title="Not paid yet"
      description={c.owed.length === 0 ? undefined : "With tax, by how late it is."}
      actions={<All section="not-paid">These bills</All>}
    >
      {c.owed.length === 0 ? (
        <p>Every bill is paid.</p>
      ) : (
        <Shares
          label="Not paid yet, by how late it is"
          tone="danger"
          shares={c.owed.map((o) => ({
            id: String(o.lateFrom),
            name: lateText(o.lateFrom),
            note: `${o.bills === 1 ? "1 bill" : `${o.bills} bills`} of ${customers(o.customers)}`,
            value: text(o.owed),
            size: asNumber(o.owed) ?? 0,
          }))}
        />
      )}
    </Card>
  );
}

function ToCome({ numbers: c, undated }: { numbers: CurrencyNumbers; undated: number }) {
  const [open, setOpen] = useState(false);
  const come = toComeOf(c);
  return (
    <Card
      title="What is to come"
      actions={come && <Opens onClick={() => setOpen(true)}>By month</Opens>}
    >
      <div className="flex flex-col gap-3">
        {come ? (
          <p>
            If nobody comes and nobody leaves, <strong>{moneyText(come.all)}</strong> is billed in
            the next twelve months, without tax.
            {come.most &&
              ` The most comes in ${monthName(come.most.month)}: ${text(come.most.net)}.`}
          </p>
        ) : (
          <p>No bill is to come.</p>
        )}
        {undated > 0 && (
          <p className="text-fg-muted">
            {undated === 1
              ? "One thing has no day from which it is billed, so it is not in this."
              : `${undated} things have no day from which they are billed, so they are not in this.`}{" "}
            <All section="renewals">Enter the days</All>
          </p>
        )}
      </div>
      {open && (
        <Dialog
          open
          onOpenChange={setOpen}
          title="What is to come, by month"
          description="The bills of the next twelve months if everybody stays, without tax. What ends on a day that is known is not in it, nor what is suspended as it is not paid."
          footer={<Button onClick={() => setOpen(false)}>Close</Button>}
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
        </Dialog>
      )}
    </Card>
  );
}

function WhoLeft({ numbers: c }: { numbers: CurrencyNumbers }) {
  const year = yearOf(c);
  if (!c.months.some((m) => m.change)) return null;
  return (
    <Card title="Who left" description="In the last twelve months, with nothing here any more.">
      {c.lost.length === 0 ? (
        <p>Nobody left.</p>
      ) : (
        <div className="flex flex-col gap-4">
          <p>
            {year.left} left, and {year.came} came. At the beginning there were {year.before}.
          </p>
          <Shares
            label="How they left"
            tone="danger"
            shares={c.lost.map((l) => ({
              id: String(l.way),
              name: leavingWays[l.way],
              note: `${text(l.monthly)} a month`,
              value: l.customers,
              size: l.customers,
            }))}
          />
        </div>
      )}
    </Card>
  );
}

type View = "billed" | "changed";

/** The months one below the other: what was billed and what came in, or what changed. */
function ByMonth({
  numbers: c,
  view,
  onView,
}: {
  numbers: CurrencyNumbers;
  view: View;
  onView: (to: View) => void;
}) {
  const months = c.months.toReversed();
  const changed = months.filter((m) => m.change);
  const now = changed.length > 0 ? view : "billed";
  return (
    <Card
      title="Month by month"
      description={
        now === "changed"
          ? "From one month to the next. The five parts are the whole change together."
          : "What bills were for is without tax. What moved is with tax: to your bank, your cash box and the payment service, and from them back to customers."
      }
    >
      <div className="flex flex-col gap-4">
        {changed.length > 0 && (
          <div>
            <SegmentedControl<View>
              legend="What of each month"
              hideLegend
              name={`months-${c.currency}`}
              value={now}
              onChange={onView}
              options={[
                { value: "billed", label: "Billed, and come in" },
                { value: "changed", label: "What changed" },
              ]}
            />
          </div>
        )}
        {now === "billed" ? (
          <Table
            name="Billed, and come in"
            heads={[
              "Month",
              "Billed",
              "Credited",
              "Came in",
              "Went back",
              "The payment service kept",
            ]}
          >
            {months.map((m) => (
              <tr key={String(m.month?.seconds)} className="border-b border-line">
                <Head>{monthText(m.month)}</Head>
                <Cell>{withCount(m.billed)}</Cell>
                <Cell>{withCount(m.credited)}</Cell>
                <Cell>{withCount(m.received)}</Cell>
                <Cell>{withCount(m.returned)}</Cell>
                <Cell>{withCount(m.fees)}</Cell>
              </tr>
            ))}
          </Table>
        ) : (
          <Table
            name="What changed, by month"
            heads={["Month", "New", "Back again", "Pay more", "Pay less", "Left", "Customers"]}
          >
            {changed.map(({ month, change, customers: n }) => (
              <tr key={String(month?.seconds)} className="border-b border-line">
                <Head>{monthText(month)}</Head>
                <Cell>{withCount(change?.fromNew, change?.customersNew)}</Cell>
                <Cell>{withCount(change?.fromBack, change?.customersBack)}</Cell>
                <Cell>{withCount(change?.fromMore)}</Cell>
                <Cell>{withCount(change?.fromLess)}</Cell>
                <Cell>{withCount(change?.fromLeft, change?.customersLeft)}</Cell>
                <Cell>{n}</Cell>
              </tr>
            ))}
          </Table>
        )}
      </div>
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
            <p className="whitespace-pre-wrap [overflow-wrap:anywhere]">{w.words}</p>
            <p className="text-fg-muted">
              {w.customerId ? (
                <Link
                  to="/console/customers/$customerId"
                  params={{ customerId: w.customerId }}
                  className={textLink}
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
