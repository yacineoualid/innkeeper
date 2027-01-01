// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Order, OrderService, UnwelcomeKind } from "@innkeeper/api";
import {
  Button,
  Checkbox,
  Dialog,
  Field,
  lampButton,
  Notice,
  needButton,
  OnLamp,
} from "@innkeeper/ui";
import { type FormEvent, useId, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { calendarDay, formatTime } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";

const byWhat: Record<UnwelcomeKind, string> = {
  [UnwelcomeKind.UNSPECIFIED]: "",
  [UnwelcomeKind.EMAIL]: "with this email address",
  [UnwelcomeKind.CARD]: "with this card",
  [UnwelcomeKind.NETWORK]: "from this internet connection",
  [UnwelcomeKind.DOMAIN]: "with any email address at its domain",
};

/** An order that is paid, and that somebody of the staff has to say yes to (ADR-0052). */
export function WaitingOrder({
  order: o,
  canManage,
  onDone,
}: {
  order: Order;
  canManage: boolean;
  onDone: (text: string) => Promise<unknown>;
}) {
  const orders = createClient(OrderService, useTransport());
  const [refusing, setRefusing] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function run(work: () => Promise<string>) {
    setBusy(true);
    setError(undefined);
    try {
      await onDone(await work());
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <OnLamp title={`${o.name} wants ${o.productName}`}>
      <div className="flex flex-wrap items-start gap-x-8 gap-y-5 text-sm">
        <div className="flex min-w-0 flex-[2_1_22rem] flex-col gap-3 [overflow-wrap:anywhere]">
          <div>
            <p>
              {o.gross && <strong>{moneyText(o.gross)}</strong>}, paid on{" "}
              {formatTime(o.reviewSince)}
              {o.trial && ", without real money"}. {o.number}.
            </p>
            <p>
              {[o.email, o.address].filter(Boolean).join(", ")}
              {o.domain && `, for ${o.domain}`}
              {o.registers && `. It registers ${o.registers}`}.
            </p>
          </div>
          <div>
            <h3 className="font-semibold">Why it waits for you</h3>
            <ul className="list-disc ps-5">
              {o.signs.map((s) => (
                <li key={s}>{s}</li>
              ))}
            </ul>
          </div>
        </div>
        <div className="flex min-w-0 flex-[1_1_15rem] flex-col gap-2.5">
          {canManage && (
            <>
              <button
                type="button"
                aria-label={`Accept it: ${o.number}`}
                disabled={busy}
                className={needButton}
                onClick={() =>
                  void run(async () => {
                    await orders.acceptOrder({ id: o.id });
                    return `The order ${o.number} is accepted, and goes on as any other.`;
                  })
                }
              >
                Accept it
              </button>
              <button
                type="button"
                aria-label={`Refuse it… ${o.number}`}
                disabled={busy}
                className={lampButton}
                onClick={() => setRefusing(true)}
              >
                Refuse it…
              </button>
            </>
          )}
          <p>
            {o.reviewUntil &&
              `If nobody does anything, the money goes back by itself on ${calendarDay(o.reviewUntil)}. `}
            They know that somebody looks at it, and not why.
          </p>
        </div>
      </div>
      {error && !refusing && <Notice tone="danger">{error}</Notice>}
      {refusing && (
        <Refuse
          order={o}
          busy={busy}
          failure={error}
          onClose={() => setRefusing(false)}
          onRefuse={(reason, unwelcome) =>
            void run(async () => {
              const { later } = await orders.refuseOrder({ id: o.id, reason, unwelcome });
              return later
                ? `The order ${o.number} is refused. The money goes back as soon as it is here, or as Stripe answers.`
                : `The order ${o.number} is refused, and the money is on its way back.`;
            })
          }
        />
      )}
    </OnLamp>
  );
}

/** Gives the money back, and takes nothing from them any more if somebody says so. */
function Refuse({
  order: o,
  busy,
  failure,
  onClose,
  onRefuse,
}: {
  order: Order;
  busy: boolean;
  failure?: string;
  onClose: () => void;
  onRefuse: (reason: string, unwelcome: UnwelcomeKind[]) => void;
}) {
  const id = useId();
  const [reason, setReason] = useState("");
  const [kinds, setKinds] = useState<UnwelcomeKind[]>([]);
  return (
    <Dialog
      open
      onOpenChange={(to) => !to && !busy && onClose()}
      title={`Refuse the order ${o.number}?`}
      description="The money goes back at once. They get an email that says so, and to whom they can write."
      footer={
        <>
          <Button type="submit" form={id} variant="danger" busy={busy}>
            Refuse it, and give the money back
          </Button>
          <Button disabled={busy} onClick={onClose}>
            Cancel
          </Button>
        </>
      }
    >
      <form
        id={id}
        aria-label={`Refuse the order ${o.number}`}
        className="flex flex-col gap-5"
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          onRefuse(reason, kinds);
        }}
      >
        {o.knownBy.length > 0 && (
          <fieldset className="flex flex-col gap-2">
            <legend className="mb-2 text-sm font-medium">
              For a year, take nothing from anybody who orders…
            </legend>
            {o.knownBy.map((k) => (
              <Checkbox
                key={k}
                label={byWhat[k]}
                checked={kinds.includes(k)}
                onChange={(e) =>
                  setKinds(e.target.checked ? [...kinds, k] : kinds.filter((x) => x !== k))
                }
              />
            ))}
          </fieldset>
        )}
        <Field
          label="Why"
          hint="For you and your staff. They do not read it."
          value={reason}
          maxLength={300}
          onChange={(e) => setReason(e.target.value)}
        />
        {failure && <Notice tone="danger">{failure}</Notice>}
      </form>
    </Dialog>
  );
}
