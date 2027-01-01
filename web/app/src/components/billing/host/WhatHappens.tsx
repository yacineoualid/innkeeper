// SPDX-License-Identifier: AGPL-3.0-only

import { type Timestamp, timestampDate, timestampFromDate } from "@bufbuild/protobuf/wkt";
import { useQuery } from "@connectrpc/connect-query";
import {
  type InvoiceDetails,
  InvoiceKind,
  InvoiceState,
  LateService,
  LateStep,
  type ListLateResponse,
  MovementKind,
  PaymentService,
} from "@innkeeper/api";
import { Card, Notice, Timeline, type TimelineStep } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { calendarDay, dayIn, sentence } from "../../../lib/format.ts";
import { courseOf, notesOn } from "../../../lib/hostBills.ts";
import { Permission } from "../../../lib/session.ts";
import { useSide } from "../../../lib/side.tsx";
import { wayName } from "../../../lib/ways.ts";
import { LateActions } from "./LateActions.tsx";

const day = 86_400_000;
const after = (ts: Timestamp, days: number) =>
  timestampFromDate(new Date(timestampDate(ts).getTime() + days * day));

/** The steps of a bill before it is late, and how it ended. */
function steps(
  d: InvoiceDetails,
  late: ListLateResponse | undefined,
  paidOn: Timestamp | undefined,
): TimelineStep[] {
  const i = d.invoice;
  if (!i) return [];
  // The first time that it went out, to one of the addresses at least.
  const mails = d.emails.filter((e) => e.letter === LateStep.UNSPECIFIED);
  const mail = mails.findLast((e) => e.sentAt) ?? mails.at(-1);
  const all: TimelineStep[] = [
    mail?.sentAt
      ? {
          id: "sent",
          state: "done",
          title: "Sent",
          children: `${dayIn(timestampDate(mail.sentAt))}, to ${mail.address}`,
        }
      : {
          id: "sent",
          state: "done",
          title: "Written",
          children: `${i.issuedOn ? calendarDay(i.issuedOn) : ""}${mail ? ". The email is on its way" : ". Not sent by email"}`,
        },
  ];
  if (i.kind === InvoiceKind.CREDIT_NOTE) return all;
  if (i.state === InvoiceState.SETTLED) {
    all.push({
      id: "end",
      state: "done",
      title: i.credited && !paidOn ? "Settled by a credit note" : paidOn ? "Paid" : "Settled",
      children: paidOn && calendarDay(paidOn),
    });
    return all;
  }
  if (i.movingSince) {
    all.push({
      id: "moving",
      state: "next",
      title: "The money is on its way",
      children: `Since ${calendarDay(i.movingSince)}`,
    });
    return all;
  }
  if (i.dueOn) {
    const over = i.state === InvoiceState.OVERDUE;
    all.push({
      id: "due",
      state: over ? "done" : "next",
      title: over ? "Was to be paid" : d.takenOn && d.way ? "Is paid by itself" : "To be paid",
      children: over
        ? calendarDay(i.dueOn)
        : d.takenOn && d.way
          ? `On ${calendarDay(d.takenOn)}, with their ${wayName(d.way)}`
          : `By ${calendarDay(i.dueOn)}`,
    });
    const rules = late?.rules;
    if (!over && rules?.on) {
      all.push({
        id: "letters",
        state: "later",
        title: "The first letter, if nobody pays",
        children: `On ${calendarDay(after(i.dueOn, rules.firstLetterDays))}`,
      });
    }
  }
  return all;
}

/** What happened with a bill, and what will if nobody does anything (ADR-0084). */
export function WhatHappens({
  details: d,
  customerId,
  canManage,
}: {
  details: InvoiceDetails;
  customerId: string;
  canManage: boolean;
}) {
  const queries = useQueryClient();
  const { can } = useSide();
  const i = d.invoice;
  const gone = customerId === "gone";
  const open = i?.state === InvoiceState.OPEN || i?.state === InvoiceState.OVERDUE;
  const late = useQuery(
    LateService.method.listLate,
    { customerId },
    { enabled: !gone && open && can(Permission.SalesRead) },
  );
  const account = useQuery(
    PaymentService.method.readAccount,
    { customerId },
    { enabled: !gone && i?.state === InvoiceState.SETTLED },
  );
  if (!i?.number) return null;
  const paidOn = account.data?.movements.find(
    (m) => m.invoiceId === i.id && m.kind === MovementKind.RECEIVED && !m.takenBack,
  )?.at;
  const bill = late.data?.bills.find((b) => b.invoiceId === i.id);
  const on = !!late.data?.rules?.on;
  const notes = bill ? notesOn(bill, on) : [];
  const problem = d.emails.find((e) => e.problem)?.problem ?? "";
  return (
    <Card title="What happens with it">
      <div className="flex flex-col gap-4">
        <Timeline
          label="What happens with it"
          steps={[...steps(d, late.data, paidOn), ...(bill ? courseOf(bill, on) : [])]}
        />
        {bill && !on && (
          <p className="text-fg-muted">No letters go out: they are turned off under Not paid.</p>
        )}
        {notes.map((n) => (
          <p key={n} className="[overflow-wrap:anywhere]">
            {n}
          </p>
        ))}
        {(bill?.problem || problem) && (
          <Notice tone="danger">
            An email about it did not go out: {sentence(bill?.problem || problem)}
          </Notice>
        )}
        {bill && canManage && (
          <LateActions bill={bill} onChange={() => queries.invalidateQueries()} />
        )}
      </div>
    </Card>
  );
}
