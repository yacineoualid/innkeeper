// SPDX-License-Identifier: AGPL-3.0-only

import { useMutation, useQuery } from "@connectrpc/connect-query";
import {
  DisputeState,
  type GatewayBalance,
  type GatewayDispute,
  type GatewayPayout,
  GatewayService,
  type Money,
} from "@innkeeper/api";
import { Badge, type BadgeTone, Button, Card, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime, sentence } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";

/** What Stripe has of the host's, what it paid out, and what people took back (ADR-0049). */
export function GatewayMoney({
  canManage,
  connected,
}: {
  canManage: boolean;
  /** An account is connected on which real money moves. */
  connected: boolean;
}) {
  const queries = useQueryClient();
  const ask = useMutation(GatewayService.method.askGateway, {
    onSettled: () => queries.invalidateQueries(),
  });
  const { data, error } = useQuery(GatewayService.method.readGatewayMoney, {});
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data) return null;
  return (
    <>
      {data.disputes.length > 0 && <Disputes disputes={data.disputes} />}
      {(connected || data.payouts.length > 0) && (
        <Card
          title="Your money at Stripe"
          description="What customers paid, without the fees, and what went to your bank."
        >
          <div className="flex flex-col gap-4 text-sm">
            {data.balances.map((b) => (
              <Has key={b.has?.currency} balance={b} waiting={data.waiting > 0} />
            ))}
            {data.askedAt && data.balances.length === 0 && <p>Nothing is there.</p>}
            {data.waiting > 0 && (
              <p>
                {data.waiting === 1
                  ? "1 entry of Stripe's statement is"
                  : `${data.waiting} entries of Stripe's statement are`}{" "}
                not in your books yet. Innkeeper waits until it knows what it is about. What it does
                not know after a day counts as not from Innkeeper.
              </p>
            )}
            {connected && (
              <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
                <span className="text-fg-muted">
                  {data.askedAt
                    ? `As Stripe said on ${formatTime(data.askedAt)}.`
                    : "Innkeeper asks Stripe every hour, and has not asked yet."}
                </span>
                {canManage && (
                  <Button busy={ask.isPending} onClick={() => ask.mutate({})}>
                    Ask Stripe now
                  </Button>
                )}
              </div>
            )}
            {ask.error && <Notice tone="danger">{errorMessage(ask.error)}</Notice>}
            {data.payouts.length > 0 && (
              <section aria-labelledby="payouts" className="flex flex-col gap-1">
                <h3 id="payouts" className="font-medium">
                  Paid out to your bank
                </h3>
                <ul aria-labelledby="payouts" className="divide-y divide-line">
                  {data.payouts.map((p) => (
                    <Payout key={p.payoutId} payout={p} />
                  ))}
                </ul>
              </section>
            )}
          </div>
        </Card>
      )}
    </>
  );
}

function Has({ balance: b, waiting }: { balance: GatewayBalance; waiting: boolean }) {
  const same = b.has?.units === b.books?.units;
  return (
    <div className="flex flex-col gap-2">
      <p className="text-base font-medium tabular-nums">{b.has && moneyText(b.has)}</p>
      {!same && !waiting && b.books && (
        <Notice tone="warning" title="Your books have another sum">
          They say {moneyText(b.books)}. If it stays so for a day, compare the statement at Stripe
          with <span className="font-mono">ledger.csv</span> from Numbers → Books, account
          “gateway”.
        </Notice>
      )}
    </div>
  );
}

const parts: { of: (p: GatewayPayout) => Money | undefined; label: string }[] = [
  { of: (p) => p.payments, label: "Payments" },
  { of: (p) => p.refunds, label: "Given back" },
  { of: (p) => p.disputes, label: "Taken back" },
  { of: (p) => p.fees, label: "Fees" },
  { of: (p) => p.elsewhere, label: "Not from Innkeeper" },
];

function payoutState(p: GatewayPayout): { label: string; tone: BadgeTone } {
  if (p.failed) return { label: "Your bank did not take it", tone: "danger" };
  if (p.inBank) return { label: "In your bank's file", tone: "success" };
  return { label: "Sent", tone: "info" };
}

function Payout({ payout: p }: { payout: GatewayPayout }) {
  const state = payoutState(p);
  const made = parts.filter((x) => x.of(p)?.units);
  return (
    <li className="flex flex-col gap-1 py-2">
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1">
        <span className="flex flex-wrap items-center gap-2">
          {p.arrivesOn && <span>{formatDate(p.arrivesOn)}</span>}
          <Badge tone={state.tone}>{state.label}</Badge>
        </span>
        <span className="font-medium tabular-nums">{p.amount && moneyText(p.amount)}</span>
      </div>
      {p.partsKnown ? (
        <p className="text-fg-muted tabular-nums">
          {made.map((x) => `${x.label} ${moneyText(x.of(p) as Money)}`).join(" · ")}
        </p>
      ) : (
        !p.failed && <p className="text-fg-muted">Stripe does not say yet what it is made of.</p>
      )}
      {p.partsKnown && !p.fits && (
        <p className="text-warning-fg">These are not the sum of it. Look at it at Stripe.</p>
      )}
      <span className="font-mono text-xs break-all text-fg-muted">{p.payoutId}</span>
    </li>
  );
}

const disputeStates: Record<DisputeState, { label: string; tone: BadgeTone }> = {
  [DisputeState.UNSPECIFIED]: { label: "Unknown", tone: "neutral" },
  [DisputeState.ASKED]: { label: "The bank asks", tone: "lamp" },
  [DisputeState.OPEN]: { label: "Taken back", tone: "danger" },
  [DisputeState.WAITING]: { label: "You answered", tone: "info" },
  [DisputeState.WON]: { label: "You have it again", tone: "success" },
  [DisputeState.LOST]: { label: "Lost", tone: "neutral" },
};

function Disputes({ disputes }: { disputes: GatewayDispute[] }) {
  return (
    <Card
      title="Taken back through a bank"
      description="Somebody told their bank to take a payment back. The bill is open again, and nothing is taken from them by itself. Speak with them first: often it is a mistake."
    >
      <ul
        aria-label="Taken back through a bank"
        className="flex flex-col divide-y divide-line text-sm"
      >
        {disputes.map((d) => {
          const state = disputeStates[d.state];
          return (
            <li key={d.disputeId} className="flex flex-col gap-1 py-2">
              <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1">
                <span className="flex flex-wrap items-center gap-2">
                  {d.customerId ? (
                    <Link
                      to="/console/bills/$customerId/$invoiceId"
                      params={{ customerId: d.customerId, invoiceId: d.invoiceId }}
                      className="font-medium underline underline-offset-4"
                    >
                      {d.customerName}, {d.invoiceNumber}
                    </Link>
                  ) : (
                    d.invoiceNumber
                  )}
                  <Badge tone={state.tone}>{state.label}</Badge>
                </span>
                <span className="font-medium tabular-nums">{d.amount && moneyText(d.amount)}</span>
              </div>
              <p>
                {d.openedAt && `${formatDate(d.openedAt)}. `}
                {sentence(d.reason.replaceAll("_", " "))}
              </p>
              {d.answerBy && (
                <p>
                  You can answer once, until {formatDate(d.answerBy)},{" "}
                  <a
                    href={`https://dashboard.stripe.com/payments/${encodeURIComponent(d.paymentId)}`}
                    target="_blank"
                    rel="noreferrer"
                    className="underline underline-offset-4"
                  >
                    at Stripe
                  </a>
                  .
                </p>
              )}
            </li>
          );
        })}
      </ul>
    </Card>
  );
}
