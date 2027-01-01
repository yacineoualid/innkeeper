// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type LateBill,
  LateService,
  LateWait,
  type LeftOut,
  type ListLateResponse,
  type Money,
} from "@innkeeper/api";
import {
  Button,
  Card,
  Door,
  EmptyState,
  Notice,
  PageHead,
  Timeline,
  textLink,
} from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { CircleCheck } from "lucide-react";
import { useState } from "react";
import { addUp, sums } from "../../lib/customers.ts";
import { errorMessage } from "../../lib/errors.ts";
import { calendarDay, formatDate, inWords, sentence } from "../../lib/format.ts";
import { courseOf, lateBy, notesOn } from "../../lib/hostBills.ts";
import { moneyText } from "../../lib/money.ts";
import { useSide } from "../../lib/side.tsx";
import { HowLettersGoOut } from "./host/HowLettersGoOut.tsx";
import { LateActions } from "./host/LateActions.tsx";

/** So many are shown at once: each takes more room than a line. */
const page = 20;

/** Bills that are not paid in time, each with where it stands on its way (ADR-0050, ADR-0084). */
export function LatePage({ canManage }: { canManage: boolean }) {
  const queries = useQueryClient();
  const { data, error, isPending } = useQuery(LateService.method.listLate, {});
  const [asks, setAsks] = useState(false);
  const [most, setMost] = useState(page);
  const changed = () => queries.invalidateQueries();
  const bills = data?.bills ?? [];
  const on = !!data?.rules?.on;
  const shown = bills.slice(0, most);
  return (
    <div className="flex flex-col gap-5">
      <PageHead
        title="Not paid"
        actions={
          data && (
            <Button
              variant={!on && canManage && data.emails ? "primary" : "secondary"}
              onClick={() => setAsks(true)}
            >
              {on || !canManage ? "How letters go out" : "Turn letters on…"}
            </Button>
          )
        }
      >
        {data && inAll(data)}
      </PageHead>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && !data.emails && <NoEmails />}
      {data && on && (data.rules?.suspendDays ?? 0) > 0 && data.transfers && (
        <Transfers late={data} canManage={canManage} onChange={changed} />
      )}
      {data && bills.length === 0 && (
        <EmptyState icon={<CircleCheck size={28} />} title="Every bill was paid in time">
          Nothing is late today.
        </EmptyState>
      )}
      {shown.length > 0 && (
        <ul aria-label="Not paid" className="flex flex-col gap-3.5">
          {shown.map((b) => (
            <Late key={b.invoiceId} bill={b} on={on} canManage={canManage} onChange={changed} />
          ))}
        </ul>
      )}
      {(bills.length > most || data?.more) && (
        <div className="flex flex-wrap items-center justify-between gap-3 text-sm text-fg-muted">
          <p>
            {shown.length} of {bills.length}
            {data?.more && " and more"}, those that are late the longest first
          </p>
          {bills.length > most && <Button onClick={() => setMost(most + page)}>Show more</Button>}
        </div>
      )}
      {data && data.leftOut.length > 0 && (
        <Without all={data.leftOut} canManage={canManage} onChange={changed} />
      )}
      {asks && data && (
        <HowLettersGoOut
          late={data}
          canManage={canManage}
          onChange={changed}
          onClose={() => setAsks(false)}
        />
      )}
    </div>
  );
}

/** How many there are, what they are about, and whether somebody hears of it. */
function inAll(late: ListLateResponse): string {
  const n = late.bills.length;
  const letters = late.rules?.on
    ? "Letters go out by themselves."
    : "Letters are turned off: nobody hears of a late bill by itself.";
  if (n === 0) return letters;
  const owed: Money[] = addUp(late.bills.map((b) => (b.owed ? [b.owed] : [])));
  const all = `${n === 1 ? "One bill" : `${inWords(n)} bills`}, ${sums(owed)}${n > 1 ? " together" : ""}`;
  return `${all}. ${letters}`;
}

function NoEmails() {
  const { staff } = useSide();
  return (
    <Notice tone="warning" title="Innkeeper cannot send emails yet">
      {staff ? (
        <>
          Letters about late bills need that. Add an email relay{" "}
          <Link to="/console/settings" hash="email" className="underline underline-offset-4">
            in the settings
          </Link>{" "}
          first.
        </>
      ) : (
        "Letters about late bills need that. It is up to your host: ask them."
      )}
    </Notice>
  );
}

interface PartProps {
  canManage: boolean;
  onChange: () => Promise<unknown>;
}

/** Until when the books know what came to the bank: nobody is suspended who may have paid. */
function Transfers({ late, canManage, onChange }: PartProps & { late: ListLateResponse }) {
  const client = createClient(LateService, useTransport());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function say() {
    setBusy(true);
    setError(undefined);
    try {
      await client.sayTransfersBooked({});
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const known = late.transfersTo
    ? `Your books know the transfers until ${calendarDay(late.transfersTo)}.`
    : "Your books do not know yet what came to your bank.";
  const booked = canManage && (
    <Button busy={busy} onClick={() => void say()}>
      All transfers until today are booked
    </Button>
  );
  if (late.blocked === LateWait.OLD_BOOKS) {
    return (
      <Notice tone="warning" title="Nothing is suspended or ends now">
        <div className="flex flex-col items-start gap-3">
          <p>
            {known} Nobody is suspended who may have paid already. Load{" "}
            <Link
              to="/console/sales/{-$section}"
              params={{ section: "payments" }}
              className="underline underline-offset-4"
            >
              a file from the bank
            </Link>
            , or enter what came and say so here.
          </p>
          {booked}
          {error && <p>{error}</p>}
        </div>
      </Notice>
    );
  }
  return (
    <section
      aria-label="Transfers"
      className="flex flex-wrap items-center justify-between gap-x-5 gap-y-3 rounded-xl border border-line bg-surface px-5 py-3.5 text-sm"
    >
      <p className="min-w-0 flex-[1_1_20rem]">
        {known}{" "}
        <span className="text-fg-muted">
          Nobody is suspended who may have paid, so they must not be more than three days behind.
        </span>
      </p>
      {booked}
      {error && <Notice tone="danger">{error}</Notice>}
    </section>
  );
}

/** One bill: whose it is and how late, where it stands, and what one can do. */
function Late({ bill: b, on, canManage, onChange }: PartProps & { bill: LateBill; on: boolean }) {
  const course = courseOf(b, on, true);
  const notes = notesOn(b, on);
  return (
    <li className="flex flex-col gap-4 rounded-xl border border-line bg-surface p-5">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <Door name={b.customerName} quiet />
        <div className="min-w-0 flex-[1_1_15rem]">
          <p className="text-lg font-semibold [overflow-wrap:anywhere]">
            <Link
              to="/console/customers/$customerId"
              params={{ customerId: b.customerId }}
              className="inline-block min-h-7 rounded-sm underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
            >
              {b.customerName}
            </Link>
          </p>
          <p className="text-sm text-fg-muted">
            <Link
              to="/console/bills/$customerId/$invoiceId"
              params={{ customerId: b.customerId, invoiceId: b.invoiceId }}
              className={textLink}
            >
              {b.number}
            </Link>
            {b.projects.length > 0 && `, for ${b.projects.join(", ")}`}. Was to be paid on{" "}
            {b.dueOn && calendarDay(b.dueOn)}.
          </p>
        </div>
        <p className="text-end max-sm:text-start">
          <span className="block text-xl font-semibold tabular-nums">
            {b.owed && moneyText(b.owed)}
          </span>{" "}
          <span className="text-sm font-semibold text-danger-fg">{lateBy(b.dueOn)}</span>
        </p>
      </div>
      {course.length > 0 && <Timeline across label={`Where ${b.number} stands`} steps={course} />}
      {b.problem && (
        <Notice tone="danger">The last letter did not go out: {sentence(b.problem)}</Notice>
      )}
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-sm">
        {canManage && <LateActions bill={b} onChange={onChange} />}
        {notes.map((n) => (
          <p key={n} className="min-w-0 text-fg-muted [overflow-wrap:anywhere]">
            {n}
          </p>
        ))}
      </div>
    </li>
  );
}

function Without({ all, canManage, onChange }: PartProps & { all: LeftOut[] }) {
  const client = createClient(LateService, useTransport());
  const [busy, setBusy] = useState("");
  const [error, setError] = useState<string>();
  async function takeIn(id: string) {
    setBusy(id);
    setError(undefined);
    try {
      await client.leaveOut({ customerId: id });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy("");
    }
  }
  return (
    <Card title="Left out" description="Nothing happens to these customers if they pay late.">
      <ul aria-label="Left out" className="divide-y divide-line text-sm">
        {all.map((l) => (
          <li
            key={l.customerId}
            className="flex flex-wrap items-center gap-x-4 gap-y-2 py-3 first:pt-0 last:pb-0"
          >
            <div className="min-w-0 flex-[1_1_16rem] [overflow-wrap:anywhere]">
              <p>
                <Link
                  to="/console/customers/$customerId"
                  params={{ customerId: l.customerId }}
                  className={textLink}
                >
                  {l.customerName}
                </Link>
                : {sentence(l.why)}
              </p>
              <p className="text-fg-muted">Since {l.at && formatDate(l.at)}</p>
            </div>
            {canManage && (
              <Button
                aria-label={`Take back: ${l.customerName}`}
                busy={busy === l.customerId}
                onClick={() => void takeIn(l.customerId)}
              >
                Take back
              </Button>
            )}
          </li>
        ))}
      </ul>
      {error && <Notice tone="danger">{error}</Notice>}
    </Card>
  );
}
