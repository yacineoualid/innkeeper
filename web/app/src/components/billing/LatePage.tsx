// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate, timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type LateBill,
  LateService,
  LateStep,
  LateWait,
  type LeftOut,
  type ListLateResponse,
} from "@innkeeper/api";
import { Button, Card, Checkbox, Field, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { dayOf, daysSince, dayText, letterName } from "../../lib/billing.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, sentence } from "../../lib/format.ts";
import { decimalText, moneyText, parseAmount } from "../../lib/money.ts";
import { useSide } from "../../lib/side.tsx";

/** Bills that are not paid in time, and what follows (ADR-0050). */
export function LatePage({ canManage }: { canManage: boolean }) {
  const queries = useQueryClient();
  const { data, error, isPending } = useQuery(LateService.method.listLate, {});
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (isPending || !data) return <p className="text-fg-muted">Loading…</p>;
  const changed = () => queries.invalidateQueries();
  return (
    <>
      <Letters
        key={`${data.rules?.on} ${data.rules?.firstLetterDays} ${data.rules?.suspendDays} ${data.rules?.endDays}`}
        late={data}
        canManage={canManage}
        onChange={changed}
      />
      {data.rules?.on && data.rules.suspendDays > 0 && data.transfers && (
        <Transfers late={data} canManage={canManage} onChange={changed} />
      )}
      <Card
        title="Not paid"
        description={
          data.bills.length === 0
            ? undefined
            : "These should have been paid by now, the oldest first."
        }
      >
        {data.bills.length === 0 ? (
          <p className="text-sm text-fg-muted">Every bill was paid in time.</p>
        ) : (
          <ul aria-label="Not paid" className="divide-y divide-line text-sm">
            {data.bills.map((b) => (
              <Late
                key={b.invoiceId}
                bill={b}
                on={!!data.rules?.on}
                canManage={canManage}
                onChange={changed}
              />
            ))}
          </ul>
        )}
        {data.more && (
          <p className="pt-3 text-sm text-fg-muted">There are more. These are the oldest ones.</p>
        )}
      </Card>
      {data.leftOut.length > 0 && (
        <Without all={data.leftOut} canManage={canManage} onChange={changed} />
      )}
    </>
  );
}

interface PartProps {
  canManage: boolean;
  onChange: () => Promise<unknown>;
}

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

function Letters({ late, canManage, onChange }: PartProps & { late: ListLateResponse }) {
  const { staff } = useSide();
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
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const end =
    rules && rules.endDays > 0
      ? ` If they do not within ${rules.endDays} days, the contract ends.`
      : "";
  const then =
    rules && rules.suspendDays > 0
      ? ` Then what they did not pay for is suspended, until they do.${end}`
      : "";
  return (
    <Card
      title="Letters about late bills"
      description={
        on
          ? `They are on. Whoever does not pay in time gets three emails, each with the bill and how to pay it.${then}`
          : "They are off. Nobody hears of it by itself if a bill is not paid in time."
      }
    >
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          void save(true);
        }}
        noValidate
        aria-label="Letters about late bills"
        className="flex flex-col gap-4 text-sm"
      >
        {canManage ? (
          <>
            <Field
              label="Days until the first one"
              hint="Counted from the day on which the bill was due."
              inputMode="numeric"
              autoComplete="off"
              className="sm:max-w-80"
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
                  className="sm:max-w-80"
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
                    className="sm:max-w-80"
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
                    className="sm:max-w-80"
                    value={endAfter}
                    onChange={(e) => setEndAfter(e.target.value)}
                  />
                )}
              </div>
            )}
          </>
        ) : (
          on && <p>The first one goes out {rules?.firstLetterDays} days after the bill was due.</p>
        )}
        {!on && canManage && <p className="font-medium">{firstOnes(late)}</p>}
        {!late.emails && (
          <Notice tone="warning">
            Innkeeper cannot send emails yet.{" "}
            {staff ? (
              <>
                Add an email relay{" "}
                <Link to="/console/settings" className="underline underline-offset-4">
                  in the settings
                </Link>{" "}
                first.
              </>
            ) : (
              "That is up to your host: ask them."
            )}
          </Notice>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
        {canManage && (
          <div className="flex flex-wrap gap-2">
            <Button type="submit" variant="primary" busy={busy}>
              {on ? "Save" : "Turn them on"}
            </Button>
            {on && (
              <Button busy={busy} onClick={() => void save(false)}>
                Turn them off
              </Button>
            )}
          </div>
        )}
      </form>
    </Card>
  );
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
    ? `Your books know the transfers until ${formatDate(late.transfersTo)}.`
    : "Your books do not know yet what came to your bank.";
  return (
    <Card
      title="Transfers"
      description="Nobody is suspended who may have paid already. So the books must not be more than three days behind your bank."
    >
      <div className="flex flex-col gap-3 text-sm">
        {late.blocked === LateWait.OLD_BOOKS ? (
          <Notice tone="warning" title="Nothing is suspended or ends now">
            {known} Load{" "}
            <Link
              to="/console/sales/{-$section}"
              params={{ section: "payments" }}
              className="underline underline-offset-4"
            >
              a file from the bank
            </Link>
            , or enter what came and say so here.
          </Notice>
        ) : (
          <p>{known}</p>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
        {canManage && (
          <div>
            <Button busy={busy} onClick={() => void say()}>
              All transfers until today are booked
            </Button>
          </div>
        )}
      </div>
    </Card>
  );
}

const waiting: Partial<Record<LateWait, string>> = {
  [LateWait.MOVING]: "The money is on its way.",
  [LateWait.DISPUTED]:
    "Their bank looks at a payment for it. Nothing happens until it has decided.",
  [LateWait.LEFT_OUT]: "Nothing happens: you leave this customer out.",
  [LateWait.OTHER_BILL]:
    "What it is for is suspended for another bill already. Letters about this one begin once that is paid.",
  [LateWait.OLD_BOOKS]:
    "It is time for the next step, but your books may be behind the bank. Say above that all transfers are booked.",
  [LateWait.NO_ANSWER]:
    "It is time for the next step, but Stripe has not answered for a day. Somebody may have paid.",
  [LateWait.GONE]:
    "Nothing happens by itself: somebody else looks after them now. What is still to be paid is between you and them.",
  [LateWait.TRANSFER]:
    "It is time for the next step, but a transfer of just this sum waits under Payments. Say first whose it is.",
};

/** Why nothing at all happens for now, not even a letter. */
const quiet = (b: LateBill) =>
  [
    LateWait.MOVING,
    LateWait.DISPUTED,
    LateWait.LEFT_OUT,
    LateWait.OTHER_BILL,
    LateWait.MORE_TIME,
    LateWait.GONE,
  ].includes(b.wait);

/** When the contract ends of what is suspended for a bill, in words. */
function theEnd(b: LateBill): string {
  if (!b.nextOn) return "";
  if (b.next === LateStep.ENDED) return `The contract ends on ${formatDate(b.nextOn)}.`;
  return b.next === LateStep.ENDS_LETTER
    ? `Next: the ${letterName(b.next)} on ${formatDate(b.nextOn)}. It ends a week later at the earliest.`
    : "";
}

/** What is suspended for a bill, before "is suspended". Projects are written as they are called. */
function itIs(b: LateBill, first = false): string {
  const reselling = `${first && b.projects.length === 0 ? "W" : "w"}hat they change as a reseller`;
  return [...b.projects, ...(b.reseller ? [reselling] : [])].join(", ");
}

/** What comes next for a bill, in words. */
function comesNext(b: LateBill, on: boolean): string {
  if (b.endedOn) {
    return `What it was for ended on ${formatDate(b.endedOn)}. If you do not expect the money any more, give the bill up on its page.`;
  }
  if (b.suspendedOn) {
    const since = `${itIs(b, true)}: suspended since ${formatDate(b.suspendedOn)}. With the payment, it goes on by itself.`;
    return [since, waiting[b.wait] ?? (on ? theEnd(b) : "")].filter(Boolean).join(" ");
  }
  if (b.wait === LateWait.MORE_TIME && b.moreUntil) {
    const why = b.moreWhy ? ` ${sentence(b.moreWhy)}` : "";
    return `They have time until ${formatDate(b.moreUntil)}.${why}`;
  }
  const wait = waiting[b.wait];
  if (wait) return wait;
  if (!on) return "";
  if (b.next === LateStep.UNSPECIFIED || !b.nextOn) {
    return "All letters went out. Nothing more happens by itself: decide what to do.";
  }
  if (b.next === LateStep.SUSPENDED) {
    return `Next: ${itIs(b)} is suspended on ${formatDate(b.nextOn)}.`;
  }
  const then = b.suspendOn
    ? ` ${itIs(b, true)} is suspended on ${formatDate(b.suspendOn)}, if it is not paid.`
    : b.small && (b.projects.length > 0 || b.reseller)
      ? " It is about a small sum, so nothing is suspended for it."
      : "";
  return `Next: the ${letterName(b.next)} on ${formatDate(b.nextOn)}.${then}`;
}

function tried(b: LateBill): string {
  if (b.tries === 0) return "";
  const times = b.tries === 1 ? "once" : b.tries === 2 ? "twice" : `${b.tries} times`;
  const said = b.refusal ? `: ${sentence(b.refusal)}` : ".";
  const again = b.tryOn ? ` Again on ${formatDate(b.tryOn)}.` : "";
  return `Tried to take it ${times}${said}${again}`;
}

type Doing = "time" | "out";

function Late({ bill: b, on, canManage, onChange }: PartProps & { bill: LateBill; on: boolean }) {
  const client = createClient(LateService, useTransport());
  const [doing, setDoing] = useState<Doing>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [sent, setSent] = useState(false);
  const ids = { customerId: b.customerId, invoiceId: b.invoiceId };
  async function run(what: () => Promise<unknown>) {
    setBusy(true);
    setError(undefined);
    try {
      await what();
      setDoing(undefined);
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const days = b.dueOn ? daysSince(timestampDate(b.dueOn)) : 0;
  const next = comesNext(b, on);
  const waits = quiet(b) || !!b.suspendedOn || !!b.endedOn;
  return (
    <li className="flex flex-col gap-2 py-3">
      <div className="flex flex-wrap items-baseline justify-between gap-x-4">
        <span className="min-w-0 break-words">
          <Link
            to="/console/bills/$customerId/$invoiceId"
            params={ids}
            className="font-medium underline underline-offset-4"
          >
            {b.number}
          </Link>{" "}
          of{" "}
          <Link
            to="/console/customers/$customerId"
            params={{ customerId: b.customerId }}
            className="underline underline-offset-4"
          >
            {b.customerName}
          </Link>
        </span>
        <span className="font-medium tabular-nums">{b.owed && moneyText(b.owed)}</span>
      </div>
      <p className="text-fg-muted">
        Due on {b.dueOn && formatDate(b.dueOn)}, {days === 1 ? "yesterday" : `${days} days ago`}
      </p>
      {b.letters.length > 0 && (
        <ul aria-label={`Letters about ${b.number}`} className="flex flex-col gap-1">
          {b.letters.map((l) => (
            <li key={l.letter}>
              {sentence(letterName(l.letter)).slice(0, -1)}: {l.sentOn && formatDate(l.sentOn)}
            </li>
          ))}
        </ul>
      )}
      {tried(b) && <p className="break-words">{tried(b)}</p>}
      {b.problem && (
        <p className="break-words text-danger-fg">
          The last letter did not go out: {sentence(b.problem)}
        </p>
      )}
      {next && !sent && <p className="break-words">{next}</p>}
      {sent && <p role="status">The letter is on its way.</p>}
      {error && <Notice tone="danger">{error}</Notice>}
      {canManage && !doing && (
        <div className="flex flex-wrap gap-2">
          {!waits && !sent && (
            <Button
              aria-label={`Write now about ${b.number}`}
              busy={busy}
              onClick={() =>
                void run(async () => {
                  await client.remindNow(ids);
                  setSent(true);
                })
              }
            >
              Write now
            </Button>
          )}
          {b.moreUntil && b.wait === LateWait.MORE_TIME ? (
            <Button
              aria-label={`Take back the time for ${b.number}`}
              busy={busy}
              onClick={() => void run(() => client.giveMoreTime(ids))}
            >
              Take the time back
            </Button>
          ) : b.wait === LateWait.LEFT_OUT || b.endedOn ? null : (
            <Button
              aria-label={`Give more time for ${b.number}`}
              disabled={busy}
              onClick={() => setDoing("time")}
            >
              Give more time…
            </Button>
          )}
          {b.wait !== LateWait.LEFT_OUT && (
            <Button
              aria-label={`Leave this customer out: ${b.customerName}`}
              disabled={busy}
              onClick={() => setDoing("out")}
            >
              Leave this customer out…
            </Button>
          )}
        </div>
      )}
      {doing === "time" && (
        <TimeForm
          busy={busy}
          onCancel={() => setDoing(undefined)}
          onDone={(until, why) =>
            void run(() => client.giveMoreTime({ ...ids, until: timestampFromDate(until), why }))
          }
        />
      )}
      {doing === "out" && (
        <OutForm
          busy={busy}
          onCancel={() => setDoing(undefined)}
          onDone={(why) => void run(() => client.leaveOut({ customerId: b.customerId, why }))}
        />
      )}
    </li>
  );
}

function TimeForm({
  busy,
  onDone,
  onCancel,
}: {
  busy: boolean;
  onDone: (until: Date, why: string) => void;
  onCancel: () => void;
}) {
  const [until, setUntil] = useState(() => dayText(new Date(Date.now() + 14 * 86_400_000)));
  const [why, setWhy] = useState("");
  const [error, setError] = useState<string>();
  function submit(event: FormEvent) {
    event.preventDefault();
    const day = dayOf(until);
    if (!day) return setError("Choose a day.");
    onDone(day, why);
  }
  return (
    <form
      onSubmit={submit}
      noValidate
      aria-label="Give more time"
      className="flex flex-col gap-3 border-s-2 border-line ps-4"
    >
      <Field
        label="They can pay until"
        type="date"
        error={error}
        className="sm:max-w-80"
        value={until}
        onChange={(e) => setUntil(e.target.value)}
      />
      <Field
        label="Why"
        hint="For you and your colleagues. You can leave it empty."
        autoComplete="off"
        maxLength={300}
        value={why}
        onChange={(e) => setWhy(e.target.value)}
      />
      <p>
        They get no letters until then, and what is suspended for it goes on. If it is not paid by
        that day, letters begin anew.
      </p>
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Give more time
        </Button>
        <Button onClick={onCancel}>Cancel</Button>
      </div>
    </form>
  );
}

function OutForm({
  busy,
  onDone,
  onCancel,
}: {
  busy: boolean;
  onDone: (why: string) => void;
  onCancel: () => void;
}) {
  const [why, setWhy] = useState("");
  const [error, setError] = useState<string>();
  function submit(event: FormEvent) {
    event.preventDefault();
    if (!why.trim()) return setError("Say why, so that it is known next year, too.");
    onDone(why);
  }
  return (
    <form
      onSubmit={submit}
      noValidate
      aria-label="Leave this customer out"
      className="flex flex-col gap-3 border-s-2 border-line ps-4"
    >
      <Field
        label="Why"
        hint="For you and your colleagues, such as: pays twice a year, as agreed."
        autoComplete="off"
        maxLength={300}
        error={error}
        value={why}
        onChange={(e) => setWhy(e.target.value)}
      />
      <p>Nothing happens to them any more if they pay late, whichever bill it is.</p>
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Leave them out
        </Button>
        <Button onClick={onCancel}>Cancel</Button>
      </div>
    </form>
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
          <li key={l.customerId} className="flex flex-wrap items-start gap-x-4 gap-y-2 py-3">
            <div className="flex min-w-0 flex-1 basis-64 flex-col gap-1">
              <p>
                <Link
                  to="/console/customers/$customerId"
                  params={{ customerId: l.customerId }}
                  className="font-medium break-words underline underline-offset-4"
                >
                  {l.customerName}
                </Link>
              </p>
              <p className="break-words">{sentence(l.why)}</p>
              <p className="text-xs text-fg-muted">Since {l.at && formatDate(l.at)}</p>
            </div>
            {canManage && (
              <Button
                aria-label={`Stop leaving out ${l.customerName}`}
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
