// SPDX-License-Identifier: AGPL-3.0-only

import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type LateBill, LateService, LateWait } from "@innkeeper/api";
import { Button, Dialog, Field, Notice } from "@innkeeper/ui";
import { type FormEvent, useId, useState } from "react";
import { dayOf, dayText } from "../../../lib/billing.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { isQuiet } from "../../../lib/hostBills.ts";

/** What the host can do about a bill that is late: on the list, and on its page. */
export function LateActions({
  bill: b,
  onChange,
}: {
  bill: LateBill;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(LateService, useTransport());
  const [window, setWindow] = useState<"time" | "out">();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [sent, setSent] = useState(false);
  const ids = { customerId: b.customerId, invoiceId: b.invoiceId };
  async function run(what: () => Promise<unknown>) {
    setBusy(true);
    setError(undefined);
    try {
      await what();
      setWindow(undefined);
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const waits = isQuiet(b) || !!b.suspendedOn || !!b.endedOn;
  const hasTime = !!b.moreUntil && b.wait === LateWait.MORE_TIME;
  const out = b.wait === LateWait.LEFT_OUT;
  return (
    <>
      <div className="flex flex-wrap items-center gap-2">
        {!waits && !sent && (
          <Button
            aria-label={`Write to them now about ${b.number}`}
            busy={busy && !window}
            onClick={() =>
              void run(async () => {
                await client.remindNow(ids);
                setSent(true);
              })
            }
          >
            Write to them now
          </Button>
        )}
        {hasTime ? (
          <Button
            aria-label={`Take the time back for ${b.number}`}
            busy={busy && !window}
            onClick={() => void run(() => client.giveMoreTime(ids))}
          >
            Take the time back
          </Button>
        ) : (
          !out &&
          !b.endedOn && (
            <Button
              aria-label={`Give more time… for ${b.number}`}
              disabled={busy}
              onClick={() => setWindow("time")}
            >
              Give more time…
            </Button>
          )
        )}
        {!out && (
          <Button
            aria-label={`Leave them out… ${b.customerName}`}
            disabled={busy}
            onClick={() => setWindow("out")}
          >
            Leave them out…
          </Button>
        )}
      </div>
      {sent && (
        <p role="status" className="text-sm">
          The letter is on its way.
        </p>
      )}
      {error && !window && <Notice tone="danger">{error}</Notice>}
      {window === "time" && (
        <MoreTime
          bill={b}
          busy={busy}
          failure={error}
          onClose={() => setWindow(undefined)}
          onDone={(until, why) =>
            void run(() => client.giveMoreTime({ ...ids, until: timestampFromDate(until), why }))
          }
        />
      )}
      {window === "out" && (
        <LeaveOut
          name={b.customerName}
          busy={busy}
          failure={error}
          onClose={() => setWindow(undefined)}
          onDone={(why) => void run(() => client.leaveOut({ customerId: b.customerId, why }))}
        />
      )}
    </>
  );
}

function MoreTime({
  bill: b,
  busy,
  failure,
  onDone,
  onClose,
}: {
  bill: LateBill;
  busy: boolean;
  failure?: string;
  onDone: (until: Date, why: string) => void;
  onClose: () => void;
}) {
  const id = useId();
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
    <Dialog
      open
      onOpenChange={(to) => !to && !busy && onClose()}
      title={`More time for ${b.number}`}
      description={`${b.customerName} gets no letters until then, and what is suspended for it goes on. If it is not paid by that day, letters begin anew.`}
      footer={
        <>
          <Button type="submit" form={id} variant="primary" busy={busy}>
            Give more time
          </Button>
          <Button onClick={onClose} disabled={busy}>
            Cancel
          </Button>
        </>
      }
    >
      <form
        id={id}
        onSubmit={submit}
        noValidate
        aria-label="Give more time"
        className="flex flex-col gap-4"
      >
        <Field
          label="They can pay until"
          type="date"
          error={error}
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
        {failure && <Notice tone="danger">{failure}</Notice>}
      </form>
    </Dialog>
  );
}

function LeaveOut({
  name,
  busy,
  failure,
  onDone,
  onClose,
}: {
  name: string;
  busy: boolean;
  failure?: string;
  onDone: (why: string) => void;
  onClose: () => void;
}) {
  const id = useId();
  const [why, setWhy] = useState("");
  const [error, setError] = useState<string>();
  function submit(event: FormEvent) {
    event.preventDefault();
    if (!why.trim()) return setError("Say why, so that it is known next year, too.");
    onDone(why);
  }
  return (
    <Dialog
      open
      onOpenChange={(to) => !to && !busy && onClose()}
      title={`Leave ${name} out?`}
      description="Nothing happens to them any more if they pay late, whichever bill it is."
      footer={
        <>
          <Button type="submit" form={id} variant="primary" busy={busy}>
            Leave them out
          </Button>
          <Button onClick={onClose} disabled={busy}>
            Cancel
          </Button>
        </>
      }
    >
      <form
        id={id}
        onSubmit={submit}
        noValidate
        aria-label="Leave them out"
        className="flex flex-col gap-4"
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
        {failure && <Notice tone="danger">{failure}</Notice>}
      </form>
    </Dialog>
  );
}
