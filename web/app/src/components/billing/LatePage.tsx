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
import { Button, Card, Field, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { dayOf, daysSince, dayText, letterName } from "../../lib/billing.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, sentence } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";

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
        key={`${data.rules?.on} ${data.rules?.firstLetterDays}`}
        late={data}
        canManage={canManage}
        onChange={changed}
      />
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
  const n = late.bills.filter((b) => b.next !== LateStep.UNSPECIFIED).length;
  if (n === 0) return "No bill is late today.";
  const days = late.rules?.firstLetterDays ?? 3;
  const when = days === 1 ? "tomorrow" : `in ${days} days`;
  return n === 1
    ? `One bill is late. Its first letter would go out ${when}. Enter first what was paid already.`
    : `${n} bills are late. Their first letters would go out ${when}. Enter first what was paid already.`;
}

function Letters({ late, canManage, onChange }: PartProps & { late: ListLateResponse }) {
  const client = createClient(LateService, useTransport());
  const on = !!late.rules?.on;
  const [days, setDays] = useState(String(late.rules?.firstLetterDays ?? 3));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function save(turnOn: boolean) {
    const n = Number(days);
    if (!/^\d{1,2}$/.test(days.trim()) || n < 1 || n > 60) {
      return setError("Enter a number of days from 1 to 60.");
    }
    setBusy(true);
    setError(undefined);
    try {
      await client.saveLateRules({ rules: { on: turnOn, firstLetterDays: n } });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Card
      title="Letters about late bills"
      description={
        on
          ? "They are on. Whoever does not pay in time gets three emails, a week apart, each with the bill and how to pay it."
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
          <Field
            label="Days until the first one"
            hint="Counted from the day on which the bill was due."
            inputMode="numeric"
            autoComplete="off"
            className="sm:max-w-80"
            value={days}
            onChange={(e) => setDays(e.target.value)}
          />
        ) : (
          on && (
            <p>The first one goes out {late.rules?.firstLetterDays} days after the bill was due.</p>
          )
        )}
        {!on && canManage && <p className="font-medium">{firstOnes(late)}</p>}
        {!late.emails && (
          <Notice tone="warning">
            Innkeeper cannot send emails yet. Add an email relay{" "}
            <Link to="/console/settings" className="underline underline-offset-4">
              in the settings
            </Link>{" "}
            first.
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

const waiting: Partial<Record<LateWait, string>> = {
  [LateWait.MOVING]: "The money is on its way.",
  [LateWait.DISPUTED]:
    "Their bank looks at a payment for it. Nothing happens until it has decided.",
  [LateWait.LEFT_OUT]: "Nothing happens: you leave this customer out.",
};

/** What comes next for a bill, in words. */
function comesNext(b: LateBill, on: boolean): string {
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
  return `Next: the ${letterName(b.next)} on ${formatDate(b.nextOn)}.`;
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
  const waits = b.wait !== LateWait.UNSPECIFIED;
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
              aria-label={`Write about ${b.number} now`}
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
          ) : b.wait === LateWait.LEFT_OUT ? null : (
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
              aria-label={`Leave out ${b.customerName}`}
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
      <p>They get no letters until then. If it is not paid by that day, letters begin anew.</p>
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
