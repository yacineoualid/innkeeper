// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate, timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type BillingProblem,
  type Cancellation,
  CancellationService,
  type ComingBill,
  EndingService,
  type ReadRenewalsResponse,
  RenewalService,
  type Undated,
} from "@innkeeper/api";
import { Button, Card, Field, Notice, PageHead } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { dayOf, dayText } from "../../lib/billing.ts";
import { addUp, sums } from "../../lib/customers.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime, inWords, sentence } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import { plusTax } from "../../lib/taxes.ts";
import { EndedProjects } from "./EndedProjects.tsx";
import { AutomaticBills, HowRenewalsWork } from "./host/HowRenewalsWork.tsx";
import { PriceChanges } from "./PriceChanges.tsx";
import { Withdrawals } from "./Withdrawals.tsx";

/** Bills that come by themselves, and what stands in their way (ADR-0048). */
export function RenewalsPage({ canManage }: { canManage: boolean }) {
  const queries = useQueryClient();
  const { data, error, isPending } = useQuery(RenewalService.method.readRenewals, {});
  const [turnsOn, setTurnsOn] = useState(false);
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (isPending || !data) return <p className="text-fg-muted">Loading…</p>;
  // Bills, accounts and what customers have change with it.
  const changed = () => queries.invalidateQueries();
  const { coming } = data;
  return (
    <div className="flex flex-col gap-5">
      <PageHead
        title="Renewals"
        actions={
          !data.automatic &&
          canManage && (
            <Button variant="primary" onClick={() => setTurnsOn(true)}>
              Turn automatic bills on…
            </Button>
          )
        }
      >
        {data.automatic
          ? `Bills come by themselves. ${soon(coming, data.more)}`
          : "Bills do not come by themselves: that is turned off."}
      </PageHead>
      {data.restoredFrom && (
        <Notice tone="warning" title="Innkeeper was put back from a backup">
          It is as it was on {formatDate(data.restoredFrom)}, and does not know the bills since. So
          it turned automatic billing off, and with it letters about late bills, removing projects
          and carrying out withdrawals. The shop is closed, and customers cannot do anything that
          takes a bill or a credit note. Before you turn it on: look up the last bill that you sent,
          and enter the number after it under Bills, with “How bills are made”. Then say below until
          when those customers are billed. What was paid through Stripe since, Innkeeper asks for by
          itself.
        </Notice>
      )}
      <Cancellations canManage={canManage} onChange={changed} />
      <Withdrawals canManage={canManage} onChange={changed} />
      {data.problems.length > 0 && (
        <Problems problems={data.problems} canManage={canManage} onChange={changed} />
      )}
      {data.undated.length > 0 && (
        <Days undated={data.undated} canManage={canManage} onChange={changed} />
      )}
      <MoneyBack />
      <Coming renewals={data} />
      <Endings />
      <PriceChanges canManage={canManage} onChange={changed} />
      <EndedProjects canManage={canManage} onChange={changed} />
      <HowRenewalsWork renewals={data} canManage={canManage} onChange={changed} />
      {turnsOn && (
        <AutomaticBills renewals={data} onChange={changed} onClose={() => setTurnsOn(false)} />
      )}
    </div>
  );
}

/** How many bills come within a month, and what they add up to in each currency. */
function soon(coming: ComingBill[], more: boolean): string {
  if (coming.length === 0) return "None is due within 30 days.";
  const n = more ? `More than ${coming.length}` : inWords(coming.length);
  const due = `${n} ${coming.length === 1 ? "is" : "are"} due within 30 days`;
  // With more than these, the sum would be a part only.
  return more
    ? `${due}.`
    : `${due}: ${sums(addUp(coming.map((b) => (b.gross ? [b.gross] : []))))}.`;
}

interface PartProps {
  canManage: boolean;
  onChange: () => Promise<unknown>;
}

const customerLink = (id: string, name: string) => (
  <Link
    to="/console/customers/$customerId"
    params={{ customerId: id }}
    className="font-medium break-words underline underline-offset-4"
  >
    {name}
  </Link>
);

function Problems({ problems, canManage, onChange }: PartProps & { problems: BillingProblem[] }) {
  const client = createClient(RenewalService, useTransport());
  const [busy, setBusy] = useState("");
  const [errors, setErrors] = useState<Record<string, string>>({});
  async function again(id: string) {
    setBusy(id);
    try {
      await client.billNow({ customerId: id });
      await onChange();
    } catch (e) {
      setErrors((all) => ({ ...all, [id]: errorMessage(e) }));
    } finally {
      setBusy("");
    }
  }
  return (
    <Card
      title="Could not be billed"
      description="Innkeeper tries again each hour. Nothing else happens to these customers by it."
    >
      <ul aria-label="Could not be billed" className="divide-y divide-line text-sm">
        {problems.map((p) => (
          <li key={p.customerId} className="flex flex-wrap items-start gap-x-4 gap-y-2 py-3">
            <div className="flex min-w-0 flex-1 basis-64 flex-col gap-1">
              <p>{customerLink(p.customerId, p.customerName)}</p>
              <p className="break-words">{errors[p.customerId] ?? sentence(p.problem)}</p>
              <p className="text-xs text-fg-muted">Since {p.since && formatDate(p.since)}</p>
            </div>
            {canManage && (
              <Button
                busy={busy === p.customerId}
                aria-label={`Try again for ${p.customerName}`}
                onClick={() => void again(p.customerId)}
              >
                Try again
              </Button>
            )}
          </li>
        ))}
      </ul>
    </Card>
  );
}

function Days({ undated, canManage, onChange }: PartProps & { undated: Undated[] }) {
  const client = createClient(RenewalService, useTransport());
  // What somebody changed. The rest is a guess.
  const [days, setDays] = useState<Record<string, string>>({});
  const dayFor = (u: Undated) =>
    days[u.subscriptionId] ?? (u.guess ? dayText(timestampDate(u.guess)) : "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function save(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    let failed: string | undefined;
    for (const u of undated) {
      const day = dayOf(dayFor(u));
      if (!day) continue;
      try {
        await client.setBilledTo({
          subscriptionId: u.subscriptionId,
          billedTo: timestampFromDate(day),
        });
      } catch (e) {
        failed = `${u.customerName}, ${u.description}: ${errorMessage(e)}`;
        break;
      }
    }
    // Those that were saved leave the list, whatever happened to the next one.
    await onChange();
    setError(failed);
    setBusy(false);
  }
  return (
    <Card
      title="Until when are these paid?"
      description="Customers have these since before bills came by themselves. They are not billed until you say the last day that is paid. The next period begins on the day after."
    >
      <form
        onSubmit={save}
        noValidate
        aria-label="Until when are these paid?"
        className="flex flex-col gap-4 text-sm"
      >
        <ul className="divide-y divide-line">
          {undated.map((u) => (
            <li key={u.subscriptionId} className="flex flex-wrap items-end gap-x-4 gap-y-2 py-3">
              <div className="flex min-w-0 flex-1 basis-64 flex-col gap-1">
                <p>{customerLink(u.customerId, u.customerName)}</p>
                <p className="break-words">{u.description}</p>
                <p className="text-xs text-fg-muted">
                  Since {u.startedAt && formatDate(u.startedAt)}
                </p>
              </div>
              {canManage && (
                <Field
                  label="Last day that is paid"
                  aria-label={`Last day that is paid: ${u.description}, ${u.customerName}`}
                  type="date"
                  value={dayFor(u)}
                  onChange={(e) =>
                    setDays((all) => ({ ...all, [u.subscriptionId]: e.target.value }))
                  }
                />
              )}
            </li>
          ))}
        </ul>
        {canManage && (
          <p className="text-fg-muted">
            The days are guesses: the end of the period that goes on, counted from the day on which
            they got it. Empty one to leave it for later.
          </p>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
        {canManage && (
          <div>
            <Button type="submit" variant="primary" busy={busy}>
              Save the days
            </Button>
          </div>
        )}
      </form>
    </Card>
  );
}

function Coming({ renewals: r }: { renewals: ReadRenewalsResponse }) {
  return (
    <Card
      title="The next 30 days"
      description={
        r.automatic
          ? "These bills will come, if nothing changes until then."
          : "These bills would come if they were on."
      }
    >
      {r.coming.length === 0 ? (
        <p className="text-fg-muted">Nothing renews.</p>
      ) : (
        <div className="overflow-x-auto">
          <table aria-label="The next 30 days" className="w-full min-w-xl text-sm">
            <thead>
              <tr className="border-b border-line text-fg-muted">
                <th scope="col" className="py-2 pe-4 text-start font-medium">
                  Bill on
                </th>
                <th scope="col" className="py-2 pe-4 text-start font-medium">
                  Customer
                </th>
                <th scope="col" className="py-2 pe-4 text-start font-medium">
                  For
                </th>
                <th scope="col" className="py-2 text-end font-medium">
                  With tax
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-line">
              {r.coming.map((b) => (
                <tr key={`${b.customerId} ${b.billOn?.seconds}`} className="align-top">
                  <td className="py-2 pe-4 whitespace-nowrap">
                    {b.billOn && formatDate(b.billOn)}
                  </td>
                  <td className="py-2 pe-4">{customerLink(b.customerId, b.customerName)}</td>
                  <td className="py-2 pe-4">
                    <ul className="flex flex-col gap-1">
                      {b.lines.map((l) => (
                        <li key={`${l.subscriptionId} ${l.from?.seconds} ${l.description}`}>
                          {l.description}
                          {l.from && l.to && (
                            <span className="text-fg-muted">
                              , {formatDate(l.from)} to {formatDate(l.to)}
                            </span>
                          )}
                        </li>
                      ))}
                    </ul>
                  </td>
                  <td className="py-2 text-end whitespace-nowrap">
                    {b.gross && moneyText(b.gross)}
                    {b.plusTax && <span className="block text-fg-muted">{plusTax(true)}</span>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {r.more && <p className="mt-3 text-sm text-fg-muted">There are more than these 100.</p>}
    </Card>
  );
}

/** What the host owes to those who have nothing any more. */
function MoneyBack() {
  const { data } = useQuery(EndingService.method.listEndings);
  if (!data || data.moneyBack.length === 0) return null;
  return (
    <Card
      title="Money to send back"
      description="These customers have nothing any more, and money with you. Transfer it, and write it down on their page with “Pay credit out…”."
    >
      <ul aria-label="Money to send back" className="divide-y divide-line">
        {data.moneyBack.map((m) => (
          <li
            key={`${m.customerId} ${m.amount?.currency}`}
            className="flex flex-wrap justify-between gap-4 py-3 first:pt-0 last:pb-0"
          >
            {customerLink(m.customerId, m.customerName)}
            <span className="font-medium tabular-nums">{m.amount && moneyText(m.amount)}</span>
          </li>
        ))}
      </ul>
    </Card>
  );
}

/** What ends, or becomes something else, on a day that is known. */
function Endings() {
  const { data, error } = useQuery(EndingService.method.listEndings);
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data || data.endings.length === 0) return null;
  return (
    <Card
      title="What ends or changes"
      description="Until its last day, each of these can be taken back."
    >
      <ul aria-label="What ends or changes" className="divide-y divide-line">
        {data.endings.map((e) => (
          <li key={e.subscriptionId} className="flex flex-col gap-0.5 py-3 first:pt-0 last:pb-0">
            <p>
              <span className="font-medium">{e.endsOn && formatDate(e.endsOn)}</span>:{" "}
              {e.description}
              {e.becomes && `, and then ${e.becomes}`} ·{" "}
              {customerLink(e.customerId, e.customerName)}
            </p>
            <p className="text-fg-muted">
              {e.becomes ? "Changed" : "Ended"} {e.byCustomer ? "by the customer" : "by you"}
              {e.saidBy && ` (${e.saidBy})`}
              {e.saidAt && ` on ${formatDate(e.saidAt)}`}
            </p>
          </li>
        ))}
      </ul>
    </Card>
  );
}

/** What came in on the page that needs no sign-in, and that Innkeeper could not enter. */
function Cancellations({ canManage, onChange }: PartProps) {
  const { data, error } = useQuery(CancellationService.method.listCancellations);
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data || data.cancellations.length === 0) return null;
  return (
    <Card
      title="Cancellations that need you"
      description="These came in on the page that needs no sign-in, and it is not clear which contract is meant, there is a cause that somebody has to judge, or no confirmation could be sent. End the contract on the customer's page: they get the day by email. If there is none, answer them. The day on which a cancellation came in counts, not the day on which you read it."
    >
      <ul aria-label="Cancellations that need you" className="divide-y divide-line text-sm">
        {data.cancellations.map((c) => (
          <CancellationItem key={c.id} cancellation={c} canManage={canManage} onChange={onChange} />
        ))}
      </ul>
    </Card>
  );
}

function CancellationItem({
  cancellation: c,
  canManage,
  onChange,
}: PartProps & { cancellation: Cancellation }) {
  const client = createClient(CancellationService, useTransport());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function close() {
    setBusy(true);
    setError(undefined);
    try {
      await client.closeCancellation({ id: c.id });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }
  return (
    <li className="flex flex-wrap items-start gap-x-4 gap-y-2 py-3">
      <div className="flex min-w-0 flex-1 basis-64 flex-col gap-1 break-words">
        <p className="font-medium">{c.contract}</p>
        <p>
          {c.name}
          {c.identity && `, ${c.identity}`} ·{" "}
          <a
            href={`mailto:${encodeURIComponent(c.email).replace("%40", "@")}`}
            className="underline underline-offset-4"
          >
            {c.email}
          </a>
        </p>
        <p>
          {c.extraordinary ? "Without notice" : "Ordinary"},{" "}
          {c.endsOn ? `on ${formatDate(c.endsOn)}` : "as soon as possible"}
        </p>
        {c.reason && <p className="whitespace-pre-wrap">“{c.reason}”</p>}
        {c.customerId && (
          <p>The address belongs to {customerLink(c.customerId, c.customerName)}.</p>
        )}
        {c.entered && c.enteredOn && (
          <p>
            Innkeeper entered it: {c.entered} ends on {formatDate(c.enteredOn)}.
          </p>
        )}
        {c.problem && <p>No confirmation could be sent: {c.problem}. Write to them yourself.</p>}
        <p className="text-xs text-fg-muted">Came in {c.receivedAt && formatTime(c.receivedAt)}</p>
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
      {canManage && (
        <Button busy={busy} aria-label={`Done: ${c.contract}`} onClick={() => void close()}>
          Done
        </Button>
      )}
    </li>
  );
}
