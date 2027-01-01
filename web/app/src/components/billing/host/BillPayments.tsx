// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  type InvoiceDetails,
  InvoiceKind,
  InvoiceState,
  MovementKind,
  PaymentService,
  type PayTry,
  PayTryState,
} from "@innkeeper/api";
import { Badge, Card, type Tone } from "@innkeeper/ui";
import { movementNames } from "../../../lib/billing.ts";
import { calendarDay, formatTime, sentence } from "../../../lib/format.ts";
import { moneyText } from "../../../lib/money.ts";
import { CopyField } from "../../panel/CopyField.tsx";

const states: Record<PayTryState, { label: string; tone: Tone }> = {
  [PayTryState.UNSPECIFIED]: { label: "Unknown", tone: "neutral" },
  [PayTryState.OPEN]: { label: "Not paid yet", tone: "neutral" },
  [PayTryState.ASKED]: { label: "The bank asks the customer", tone: "info" },
  [PayTryState.MOVING]: { label: "On its way", tone: "info" },
  [PayTryState.PAID]: { label: "Paid", tone: "success" },
  [PayTryState.CANCELLED]: { label: "Over", tone: "neutral" },
  [PayTryState.ODD]: { label: "Not booked", tone: "danger" },
};

/** With what somebody paid, such as "Visa 4242" or "sepa debit 3000". */
export function wayText(t: Pick<PayTry, "wayKind" | "wayBrand" | "wayLast4">): string {
  const name = (t.wayBrand || t.wayKind).replaceAll("_", " ");
  if (!name) return "";
  return `${t.wayBrand ? sentence(name).replace(/\.$/, "") : name} ${t.wayLast4}`.trim();
}

/** The movements that are about what was paid of a bill, and not about the bill itself. */
const payments = [
  MovementKind.RECEIVED,
  MovementKind.APPLIED,
  MovementKind.TAKEN_BACK,
  MovementKind.WRITTEN_OFF,
];

/** What was paid of a bill, with which link it can be, and what was tried. */
export function BillPayments({
  details: d,
  customerId,
}: {
  details: InvoiceDetails;
  /** "gone" for a customer who is. */
  customerId: string;
}) {
  const i = d.invoice;
  const has = !!i?.number && i.kind !== InvoiceKind.CREDIT_NOTE;
  const { data } = useQuery(
    PaymentService.method.readAccount,
    { customerId },
    { enabled: has && customerId !== "gone" },
  );
  if (!has) return null;
  const open = i.state !== InvoiceState.SETTLED;
  const moved = (data?.movements ?? []).filter(
    (m) => m.invoiceId === i.id && payments.includes(m.kind),
  );
  const untouched = open && i.owed?.units === i.gross?.units;
  return (
    <Card title="Payments">
      <div className="flex flex-col gap-4">
        {moved.length > 0 && (
          <ul aria-label="What was paid" className="divide-y divide-line">
            {moved.map((m) => (
              <li key={m.id} className="flex flex-wrap justify-between gap-x-4 py-2 first:pt-0">
                <span className="min-w-0 [overflow-wrap:anywhere]">
                  {m.at && `${calendarDay(m.at)}: `}
                  {movementNames[m.kind]}
                  {m.takenBack && " (taken back)"}
                  {m.note && <span className="text-fg-muted"> · {m.note}</span>}
                </span>
                <span className="font-medium tabular-nums">
                  {m.amount && m.amount.units !== 0n && moneyText(m.amount)}
                </span>
              </li>
            ))}
          </ul>
        )}
        {moved.length === 0 && (
          <p className="text-fg-muted">
            {untouched
              ? "Nothing came yet."
              : open
                ? `${i.owed && moneyText(i.owed)} of it is still to be paid.`
                : "Nothing is owed for it."}
          </p>
        )}
        {d.payUrl && (
          <CopyField
            label="Link for paying"
            caption="Whoever has this link can pay the bill, without signing in"
            value={d.payUrl}
          />
        )}
        {d.tries.length > 0 && (
          <ul aria-label="What was tried" className="flex flex-col divide-y divide-line">
            {d.tries.map((t) => (
              <Tried key={`${t.paymentId} ${t.at?.seconds}`} pay={t} />
            ))}
          </ul>
        )}
      </div>
    </Card>
  );
}

function Tried({ pay: t }: { pay: PayTry }) {
  return (
    <li className="flex flex-col gap-1 py-2">
      <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <Badge tone={states[t.state].tone}>{states[t.state].label}</Badge>
        <span>
          {t.amount && moneyText(t.amount)}
          {wayText(t) && `, ${wayText(t)}`}
          {t.at && `, ${formatTime(t.at)}`}
          {t.byItself && ", by itself"}
          {t.trial && ", for trying out"}
        </span>
      </span>
      {t.refusal && (
        <span className="text-fg-muted">
          {t.refusedAt && `${formatTime(t.refusedAt)}: `}
          {t.refusal}
        </span>
      )}
      {t.problem && <span className="text-danger-fg">{sentence(t.problem)}</span>}
      {t.paymentId && (
        <span className="font-mono text-xs break-all text-fg-muted">{t.paymentId}</span>
      )}
    </li>
  );
}
