// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { LateService, LateStep, type ListLateResponse } from "@innkeeper/api";
import { Button, Checkbox, Dialog, Field, Notice } from "@innkeeper/ui";
import { type FormEvent, useId, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { rulesText } from "../../../lib/hostBills.ts";
import { decimalText, parseAmount } from "../../../lib/money.ts";

/** Who hears of it first once letters are on, in words. */
function firstOnes(late: ListLateResponse): string {
  const n = late.bills.filter((b) => b.next !== LateStep.UNSPECIFIED && !b.suspendedOn).length;
  if (n === 0) return "No bill is late today.";
  const days = late.rules?.firstLetterDays ?? 3;
  const when = days === 1 ? "tomorrow" : `in ${days} days`;
  return n === 1
    ? `One bill is late. Its first letter would go out ${when}. Enter first what was paid already.`
    : `${n} bills are late. Their first letters would go out ${when}. Enter first what was paid already.`;
}

const least = 7;
const leastEnd = 14;

/** The window in which one says after how many days which letter goes out, and what follows (ADR-0050). */
export function HowLettersGoOut({
  late,
  canManage,
  onChange,
  onClose,
}: {
  late: ListLateResponse;
  canManage: boolean;
  onChange: () => Promise<unknown>;
  onClose: () => void;
}) {
  const id = useId();
  const client = createClient(LateService, useTransport());
  const rules = late.rules;
  const on = !!rules?.on;
  const [days, setDays] = useState(String(rules?.firstLetterDays ?? 3));
  const [suspends, setSuspends] = useState((rules?.suspendDays ?? 14) > 0);
  const [after, setAfter] = useState(String(rules?.suspendDays || 14));
  const [ends, setEnds] = useState((rules?.endDays ?? 45) > 0);
  const [endAfter, setEndAfter] = useState(String(rules?.endDays || 45));
  const [sums, setSums] = useState(() =>
    (rules?.least ?? []).map((m) => ({
      currency: m.currency,
      decimals: m.decimals ?? 2,
      text: decimalText(m.units, m.decimals ?? 2),
    })),
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function save(turnOn: boolean) {
    const n = Number(days);
    if (!/^\d{1,2}$/.test(days.trim()) || n < 1 || n > 60) {
      return setError("Enter a number of days from 1 to 60 until the first letter.");
    }
    const stop = Number(after);
    if (suspends && (!/^\d{1,2}$/.test(after.trim()) || stop < least || stop > 90)) {
      return setError(`Enter a number of days from ${least} to 90 until something is suspended.`);
    }
    const end = Number(endAfter);
    if (suspends && ends && (!/^\d{1,3}$/.test(endAfter.trim()) || end < leastEnd || end > 365)) {
      return setError(`Enter a number of days from ${leastEnd} to 365 until something ends.`);
    }
    const amounts = [];
    for (const m of sums) {
      const units = parseAmount(m.text, m.decimals);
      if (units === undefined) return setError(`Enter a sum in ${m.currency}, such as 5.00.`);
      amounts.push({ units, currency: m.currency, decimals: m.decimals });
    }
    setBusy(true);
    setError(undefined);
    try {
      await client.saveLateRules({
        rules: {
          on: turnOn,
          firstLetterDays: n,
          suspendDays: suspends ? stop : 0,
          endDays: suspends && ends ? end : 0,
          least: amounts,
        },
      });
      await onChange();
      onClose();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(to) => !to && !busy && onClose()}
      title="How letters go out"
      description={rulesText(rules)}
      footer={
        <>
          {canManage && (
            <Button type="submit" form={id} variant="primary" busy={busy}>
              {on ? "Save" : "Turn them on"}
            </Button>
          )}
          {canManage && on && (
            <Button busy={busy} onClick={() => void save(false)}>
              Turn them off
            </Button>
          )}
          <Button onClick={onClose} disabled={busy}>
            {canManage ? "Cancel" : "Close"}
          </Button>
        </>
      }
    >
      <form
        id={id}
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          void save(true);
        }}
        noValidate
        aria-label="How letters go out"
        className="flex flex-col gap-4 text-sm"
      >
        {canManage && (
          <>
            <Field
              label="Days until the first one"
              hint="Counted from the day on which the bill was due."
              inputMode="numeric"
              autoComplete="off"
              value={days}
              onChange={(e) => setDays(e.target.value)}
            />
            <Checkbox
              label="Suspend what is not paid for"
              hint="Sites and programs stand still, and mail that comes in is kept. It goes on by itself with the payment."
              checked={suspends}
              onChange={(e) => setSuspends(e.target.checked)}
            />
            {suspends && (
              <div className="flex flex-col gap-4 border-s-2 border-line ps-4">
                <Field
                  label="Days after the first letter"
                  hint="Each letter says the day. It is never on a Friday or a weekend, nor over Christmas."
                  inputMode="numeric"
                  autoComplete="off"
                  value={after}
                  onChange={(e) => setAfter(e.target.value)}
                />
                {sums.map((m, i) => (
                  <Field
                    key={m.currency}
                    label={`Not for less than, in ${m.currency}`}
                    hint={i === 0 ? "All that a customer is late with counts together." : undefined}
                    inputMode="decimal"
                    autoComplete="off"
                    value={m.text}
                    onChange={(e) =>
                      setSums((all) =>
                        all.map((o) =>
                          o.currency === m.currency ? { ...o, text: e.target.value } : o,
                        ),
                      )
                    }
                  />
                ))}
                <Checkbox
                  label="End what stays unpaid"
                  hint="They read of it a week before. What you billed for the time after it comes back, and the rest stays owed. They can still download what is in the project’s backups."
                  checked={ends}
                  onChange={(e) => setEnds(e.target.checked)}
                />
                {ends && (
                  <Field
                    label="Days after it was suspended"
                    inputMode="numeric"
                    autoComplete="off"
                    value={endAfter}
                    onChange={(e) => setEndAfter(e.target.value)}
                  />
                )}
              </div>
            )}
          </>
        )}
        {!on && canManage && <p className="font-medium">{firstOnes(late)}</p>}
        {error && <Notice tone="danger">{error}</Notice>}
      </form>
    </Dialog>
  );
}
