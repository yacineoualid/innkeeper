// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  AheadService,
  type BillAhead,
  type BillBehind,
  InvoiceService,
  PaymentService,
  type Way,
  WayService,
} from "@innkeeper/api";
import { Card, Columns, Notice, needButton } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { calendarDay } from "../../../lib/format.ts";
import { moneyText } from "../../../lib/money.ts";
import { aheadFor, aheadText, owes, runsOut, stepsOf, whyLate } from "../../../lib/ownBills.ts";
import { wayName } from "../../../lib/ways.ts";
import { Opens } from "../../Opens.tsx";
import { BuyerCard } from "../../sales/BuyerCard.tsx";
import { BalanceText, MovementItem } from "../CustomerAccount.tsx";
import { OldBills } from "../OldBills.tsx";
import { BillList } from "./BillList.tsx";
import { HowYouPay, useAddWay } from "./HowYouPay.tsx";

/** What a customer was billed, what comes next, and how they pay (ADR-0082). */
export function CustomerBills({
  customerId,
  head,
  canManage,
}: {
  customerId: string;
  /** The title, with how they stand. */
  head: (says?: string) => ReactNode;
  canManage: boolean;
}) {
  const account = useQuery(PaymentService.method.readAccount, { customerId });
  const bills = useQuery(InvoiceService.method.listInvoices, { customerId });
  // What comes is not there where nothing is sold any more. The rest of the page is.
  const ahead = useQuery(AheadService.method.readAhead, { customerId }, { retry: false }).data;
  const way = useQuery(WayService.method.readWay, { customerId }, { retry: false }).data;
  const error = account.error ?? bills.error;
  const [next, ...later] = ahead?.bills ?? [];
  const list = bills.data?.invoices;
  return (
    <>
      {head(account.data && owes(account.data.balances))}
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {ahead?.late.map((b) => (
        <LateBill key={b.invoiceId} customerId={customerId} bill={b} way={way?.way} />
      ))}
      {way?.way && way.automatic && canManage && runsOut(way.way, next) && (
        <CardEnds customerId={customerId} way={way.way} />
      )}
      {account.data?.others.map((o) => (
        <Notice key={o.sellerId} tone="info" title={`With ${o.sellerName}, from before`}>
          <BalanceText balances={o.balances} own />
        </Notice>
      ))}
      <Columns
        beside={
          <>
            {next && <NextBill bill={next} later={later} />}
            <HowYouPay customerId={customerId} canManage={canManage} />
            <BuyerCard customerId={customerId} title="What your bills say" canManage={canManage} />
          </>
        }
      >
        {bills.isPending && <p className="text-fg-muted">Loading…</p>}
        {list?.length === 0 && (
          <Card title="Your bills">
            <p className="text-fg-muted">
              There are none yet.
              {next?.billOn && ` The first comes on ${calendarDay(next.billOn)}.`}
            </p>
          </Card>
        )}
        {list && list.length > 0 && <BillList customerId={customerId} invoices={list} />}
        {account.data && account.data.movements.length > 0 && (
          <Moved>
            <ul aria-label="All that moved" className="divide-y divide-line">
              {account.data.movements.map((m) => (
                <MovementItem key={m.id} movement={m} />
              ))}
            </ul>
          </Moved>
        )}
        <OldBills customerId={customerId} own />
      </Columns>
    </>
  );
}

const lamp =
  "flex flex-wrap gap-x-8 gap-y-4 rounded-xl border border-transparent bg-lamp px-5 py-5 text-on-lamp sm:px-6";

/** A bill that is not paid in time, with what comes on which day. */
function LateBill({
  customerId,
  bill: b,
  way,
}: {
  customerId: string;
  bill: BillBehind;
  way?: Way;
}) {
  const steps = stepsOf(b);
  return (
    <section aria-label={`Needs you: bill ${b.number}`} className={lamp}>
      <div className="min-w-0 flex-[1_1_20rem]">
        <h2 className="text-lg font-semibold">
          {b.owed && moneyText(b.owed)} should have been paid
          {b.dueOn && ` by ${calendarDay(b.dueOn)}`}
        </h2>
        <p className="mt-0.5 text-sm">
          {whyLate(b, way)} It is for bill {b.number}.
        </p>
        <Link
          to="/panel/bills/$customerId/$invoiceId"
          params={{ customerId, invoiceId: b.invoiceId }}
          className={`mt-3.5 ${needButton}`}
        >
          Pay it now<span className="sr-only">: bill {b.number}</span>
        </Link>
      </div>
      {steps.length > 0 && (
        <div className="min-w-0 flex-[1_1_20rem] text-sm">
          <h3 className="font-semibold">If nothing comes</h3>
          <dl className="mt-1 flex flex-col divide-y divide-on-lamp/25">
            {steps.map((s) => (
              <div key={s.says} className="flex gap-4 py-2">
                <dt className="w-28 shrink-0 font-semibold">{s.on}</dt>
                <dd className="min-w-0">{s.says}</dd>
              </div>
            ))}
          </dl>
        </div>
      )}
    </section>
  );
}

/** The card from which the bills are taken ends before the next one is. */
function CardEnds({ customerId, way }: { customerId: string; way: Way }) {
  const add = useAddWay(customerId);
  const now = new Date();
  const months = (way.endsYear - now.getFullYear()) * 12 + way.endsMonth - (now.getMonth() + 1);
  const when =
    months < 0
      ? "has run out"
      : months === 0
        ? "runs out this month"
        : `runs out in ${new Date(way.endsYear, way.endsMonth - 1, 1).toLocaleDateString(undefined, { month: "long" })}`;
  return (
    <section aria-label="Needs you: your card" className={`${lamp} items-center`}>
      <div className="min-w-0 flex-[1_1_20rem]">
        <h2 className="text-lg font-semibold">
          Your {wayName(way)} {when}
        </h2>
        <p className="mt-0.5 text-sm">The next bill could not be taken from it any more.</p>
        {add.error && <p className="mt-1 text-sm font-semibold">{add.error}</p>}
      </div>
      <button
        type="button"
        className={needButton}
        disabled={add.busy}
        onClick={() => void add.go()}
      >
        Give another card
      </button>
    </section>
  );
}

/** The next bill, and those after it. */
function NextBill({ bill: b, later }: { bill: BillAhead; later: BillAhead[] }) {
  return (
    <Card title="The next one">
      <p className="text-3xl font-semibold tabular-nums">{b.gross && moneyText(b.gross)}</p>
      <p className="mt-1.5 text-fg-muted">
        {aheadText(b)}
        {b.plusTax && " A tax comes on top."}
      </p>
      {later.length > 0 && (
        <ul
          aria-label="Those after it"
          className="mt-3.5 flex flex-col gap-1.5 border-t border-line pt-3.5 text-fg-muted"
        >
          {later.slice(0, 3).map((l) => (
            <li key={`${l.billOn?.seconds} ${aheadFor(l)}`}>
              {l.dueOn && `${calendarDay(l.dueOn)}: `}
              {l.gross && moneyText(l.gross)} for {aheadFor(l)}
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

function Moved({ children }: { children: ReactNode }) {
  const [open, setOpen] = useState(false);
  return (
    <div className="rounded-xl border border-line bg-surface px-5 text-sm">
      <Opens
        title="All that moved"
        says="Each bill and each payment, one after the other"
        open={open}
        onToggle={() => setOpen(!open)}
      >
        {children}
      </Opens>
    </div>
  );
}
