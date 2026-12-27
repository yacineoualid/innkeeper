// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { SubscriptionService, type Withdrawal, WithdrawalService } from "@innkeeper/api";
import { Button, Card, Notice, SelectField } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import { nameOf } from "../sales/EndIt.tsx";

interface Props {
  canManage: boolean;
  onChange: () => Promise<unknown>;
}

/** What Innkeeper could not carry out by itself of what consumers withdrew from (ADR-0051). */
export function Withdrawals({ canManage, onChange }: Props) {
  const { data, error } = useQuery(WithdrawalService.method.listWithdrawals);
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data || data.withdrawals.length === 0) return null;
  return (
    <Card
      title="Withdrawals that need you"
      description="Consumers can withdraw from an order within 14 days, without a reason. These are not clear, or money is still to go back with a transfer. The day on which one came in counts, not the day on which you read it. If they may withdraw, the money has to be back 14 days after that."
    >
      <ul aria-label="Withdrawals that need you" className="divide-y divide-line text-sm">
        {data.withdrawals.map((w) => (
          <Item key={w.id} withdrawal={w} canManage={canManage} onChange={onChange} />
        ))}
      </ul>
    </Card>
  );
}

function Item({ withdrawal: w, canManage, onChange }: Props & { withdrawal: Withdrawal }) {
  const client = createClient(WithdrawalService, useTransport());
  const [choosing, setChoosing] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function close() {
    setBusy(true);
    setError(undefined);
    try {
      await client.closeWithdrawal({ id: w.id });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }
  const ready = w.toSend ? "I sent it" : "Done";
  const customer = w.customerId && (
    <Link
      to="/console/customers/$customerId"
      params={{ customerId: w.customerId }}
      className="font-medium underline underline-offset-4"
    >
      {w.customerName}
    </Link>
  );
  return (
    <li className="flex flex-wrap items-start gap-x-4 gap-y-2 py-3">
      <div className="flex min-w-0 flex-1 basis-64 flex-col gap-1 break-words">
        <p className="font-medium">{w.contract}</p>
        <p>
          {w.name} ·{" "}
          <a
            href={`mailto:${encodeURIComponent(w.email).replace("%40", "@")}`}
            className="underline underline-offset-4"
          >
            {w.email}
          </a>
        </p>
        {customer && (
          <p>
            {w.carriedOut || w.refused ? "It is about" : "It seems to be about"} {customer}.
          </p>
        )}
        {w.toSend && (
          <p>
            {w.notToBeHad
              ? "This could not be had, so Innkeeper took the contract back."
              : "It is over."}{" "}
            Send <strong>{moneyText(w.toSend)}</strong> back with a transfer by{" "}
            <strong>{w.moneyBy && formatDate(w.moneyBy)}</strong>, and write that down on the
            customer’s page.
          </p>
        )}
        {w.refused && (
          <p>
            The customer says that it was not them, so nothing changed. Talk to them if in doubt.
          </p>
        )}
        {!w.carriedOut && !w.refused && (
          <p>
            {customer
              ? "Look what they mean. If nothing fits, they are too late or a firm: answer them, and offer to end it."
              : "Nobody with this address ordered something that fits. Look for the customer, and withdraw from it on their page, or answer them."}{" "}
            If they may, their money has to be back by {w.moneyBy && formatDate(w.moneyBy)}.
          </p>
        )}
        {w.problem && <p>No receipt could be sent: {w.problem}. Write to them yourself.</p>}
        <p className="text-xs text-fg-muted">Came in {w.receivedAt && formatTime(w.receivedAt)}</p>
        {error && <Notice tone="danger">{error}</Notice>}
        {choosing && (
          <CarryOut withdrawal={w} onChange={onChange} onClose={() => setChoosing(false)} />
        )}
      </div>
      {canManage && !choosing && (
        <div className="flex flex-wrap gap-2">
          {w.customerId && !w.carriedOut && !w.refused && (
            <Button aria-label={`Carry it out… ${w.contract}`} onClick={() => setChoosing(true)}>
              Carry it out…
            </Button>
          )}
          <Button busy={busy} aria-label={`${ready}: ${w.contract}`} onClick={() => void close()}>
            {ready}
          </Button>
        </div>
      )}
    </li>
  );
}

/** Says which contract is meant, and withdraws from it as of the day on which it came in. */
function CarryOut({
  withdrawal: w,
  onChange,
  onClose,
}: {
  withdrawal: Withdrawal;
  onChange: () => Promise<unknown>;
  onClose: () => void;
}) {
  const transport = useTransport();
  const rights = useQuery(WithdrawalService.method.listRights, {
    customerId: w.customerId,
    withdrawalId: w.id,
  });
  const has = useQuery(SubscriptionService.method.listSubscriptions, { customerId: w.customerId });
  const [chosen, setChosen] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const all = (rights.data?.rights ?? []).map((r) => {
    const s = has.data?.subscriptions.find((x) => x.id === r.subscriptionId);
    return { ...r, name: s ? nameOf(s) : r.projectName };
  });
  const right = all.find((r) => r.subscriptionId === chosen) ?? all[0];
  async function withdraw(subscriptionId: string) {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(WithdrawalService, transport).withdrawFrom({
        customerId: w.customerId,
        subscriptionId,
        withdrawalId: w.id,
      });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }
  const problem = error ?? (rights.error && errorMessage(rights.error));
  return (
    <section
      aria-label={`Carry out: ${w.contract}`}
      className="mt-2 flex flex-col gap-3 rounded-md border border-line p-3"
    >
      {rights.isPending && <p className="text-fg-muted">Loading…</p>}
      {rights.data && !right && (
        <p>On the day on which it came in, they could not withdraw from anything that they have.</p>
      )}
      {right && (
        <>
          <SelectField
            label="What they mean"
            value={right.subscriptionId}
            onChange={(e) => setChosen(e.target.value)}
          >
            {all.map((r) => (
              <option key={r.subscriptionId} value={r.subscriptionId}>
                {r.name}
              </option>
            ))}
          </SelectField>
          <p>
            It is over at once
            {right.projectName && `, and the project ${right.projectName} is suspended`}.{" "}
            {right.back ? `They get ${moneyText(right.back)} back.` : "Nothing comes back."}
          </p>
        </>
      )}
      {problem && <Notice tone="danger">{problem}</Notice>}
      <div className="flex flex-wrap gap-2">
        {right && (
          <Button variant="danger" busy={busy} onClick={() => void withdraw(right.subscriptionId)}>
            Carry it out
          </Button>
        )}
        <Button onClick={onClose} disabled={busy}>
          Back
        </Button>
      </div>
    </section>
  );
}
