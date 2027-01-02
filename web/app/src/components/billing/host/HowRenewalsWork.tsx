// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type ComingBill,
  EndingService,
  type ListEndedResponse,
  PriceChangeService,
  type ReadRenewalsResponse,
  RenewalService,
} from "@innkeeper/api";
import { Button, Checkbox, Dialog, Field, Notice, Rule, Rules, Switch, Under } from "@innkeeper/ui";
import { type FormEvent, type ReactNode, useId, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { capital } from "../../../lib/format.ts";

interface PartProps {
  canManage: boolean;
  onChange: () => Promise<unknown>;
}

type Window = "bills" | "reminders" | "removal";

const days = (n: number) => (n === 1 ? "one day" : `${n} days`);

/** What was set up once about what renews and ends, each in a sentence with its own way to change it. */
export function HowRenewalsWork({
  renewals: r,
  canManage,
  onChange,
}: PartProps & { renewals: ReadRenewalsResponse }) {
  const client = createClient(EndingService, useTransport());
  const endings = useQuery(EndingService.method.listEndings).data;
  const ended = useQuery(EndingService.method.listEnded).data;
  const [window, setWindow] = useState<Window>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const close = () => setWindow(undefined);
  async function save(change: { leaveEarly?: boolean; allBack?: boolean }) {
    if (!endings) return;
    setBusy(true);
    setError(undefined);
    try {
      await client.saveEndingRules({
        leaveEarly: endings.leaveEarly,
        allBack: endings.allBack,
        ...change,
      });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const change = (what: Window, about: string) =>
    canManage && (
      <Button aria-label={`Change… ${about}`} onClick={() => setWindow(what)}>
        Change…
      </Button>
    );
  return (
    <section aria-labelledby="how-it-works" className="flex flex-col gap-2.5">
      <h2 id="how-it-works" className="text-lg font-semibold">
        How it works here
      </h2>
      <Under>
        <Rules label="How it works here">
          <Rule
            name="Bills that come by themselves"
            holds={
              r.automatic
                ? r.leadDays === 0
                  ? "They come on the day on which a period begins"
                  : `They come ${days(r.leadDays)} before a period begins`
                : "They are off"
            }
            action={change("bills", "Bills that come by themselves")}
          >
            {r.automatic
              ? "What is new is billed at once."
              : "Nothing is billed until you write a bill yourself."}
          </Rule>
          <Rule
            name="Reminders of what renews"
            holds={
              r.remindDays === 0
                ? "None"
                : capital(`${days(r.remindDays)} before a period of half a year or more begins`)
            }
            action={change("reminders", "Reminders of what renews")}
          >
            {r.remindShort
              ? "Consumers hear twice a year of what they pay by the month or quarter, too."
              : "Of what is paid by the month or quarter, nobody is reminded."}
          </Rule>
          {endings && (
            <>
              <Rule
                name="Leaving after the first period"
                holds={
                  endings.leaveEarly
                    ? "Consumers can leave at any time with a month’s notice"
                    : "All have it until the end of the period that goes on"
                }
                action={
                  <Switch
                    label="Consumers can leave early"
                    hideLabel
                    checked={endings.leaveEarly}
                    disabled={!canManage || busy}
                    onChange={(on) => void save({ leaveEarly: on })}
                  />
                }
              >
                German law asks for it. Firms have it until the end of their period either way.
              </Rule>
              <Rule
                name="Withdrawing within 14 days"
                holds={
                  endings.allBack
                    ? "Consumers get all of it back"
                    : "Consumers pay for the days until they withdraw"
                }
                action={
                  <Switch
                    label="All of it comes back"
                    hideLabel
                    checked={endings.allBack}
                    disabled={!canManage || busy}
                    onChange={(on) => void save({ allBack: on })}
                  />
                }
              >
                That is for those who asked you to begin at once, as the law has it.
              </Rule>
            </>
          )}
          {ended && (
            <Rule
              name="Projects whose product has ended"
              holds={
                ended.remove
                  ? `They are removed ${days(ended.removeDays)} after the end`
                  : "They stay until you remove them"
              }
              action={change("removal", "Projects whose product has ended")}
            >
              {ended.remove &&
                "Their owners get an email a week before, and a last backup is kept for 30 days."}
            </Rule>
          )}
        </Rules>
      </Under>
      {error && <Notice tone="danger">{error}</Notice>}
      {window === "bills" && <AutomaticBills renewals={r} onChange={onChange} onClose={close} />}
      {window === "reminders" && <Reminders renewals={r} onChange={onChange} onClose={close} />}
      {window === "removal" && ended && (
        <Removal ended={ended} onChange={onChange} onClose={close} />
      )}
    </section>
  );
}

/** A window with a small form, which closes once it is saved. */
function Form({
  title,
  description,
  save,
  button = "Save",
  more,
  onClose,
  children,
}: {
  title: string;
  description?: ReactNode;
  /** Returns what is wrong with what was entered, or nothing once it is saved. */
  save: () => Promise<string | undefined>;
  button?: string;
  /** Another way to save, such as to turn it off. */
  more?: { button: string; save: () => Promise<string | undefined> };
  onClose: () => void;
  children: ReactNode;
}) {
  const id = useId();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function run(what: () => Promise<string | undefined>) {
    setBusy(true);
    setError(undefined);
    try {
      const wrong = await what();
      if (!wrong) return onClose();
      setError(wrong);
    } catch (e) {
      setError(errorMessage(e));
    }
    setBusy(false);
  }
  return (
    <Dialog
      open
      onOpenChange={(to) => !to && !busy && onClose()}
      title={title}
      description={description}
      footer={
        <>
          <Button type="submit" form={id} variant="primary" busy={busy}>
            {button}
          </Button>
          {more && (
            <Button busy={busy} onClick={() => void run(more.save)}>
              {more.button}
            </Button>
          )}
          <Button onClick={onClose} disabled={busy}>
            Cancel
          </Button>
        </>
      }
    >
      <form
        id={id}
        aria-label={title}
        noValidate
        className="flex flex-col gap-4"
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          void run(save);
        }}
      >
        {children}
        {error && <Notice tone="danger">{error}</Notice>}
      </form>
    </Dialog>
  );
}

interface WindowProps {
  onChange: () => Promise<unknown>;
  onClose: () => void;
}

/** What turning it on does at once, in words. */
function atOnce(coming: ComingBill[]): string {
  const now = coming.filter((b) => b.due).length;
  if (now === 0) return "No bill is due today.";
  return now === 1
    ? "One bill is due, and goes out at once."
    : `${now} bills are due, and go out at once.`;
}

/** Turns on that bills come by themselves, or off, and says how many days before a period. */
export function AutomaticBills({
  renewals: r,
  onChange,
  onClose,
}: WindowProps & { renewals: ReadRenewalsResponse }) {
  const client = createClient(RenewalService, useTransport());
  const [lead, setLead] = useState(String(r.leadDays));
  const save = (automatic: boolean) => async () => {
    if (!/^\d{1,2}$/.test(lead.trim()) || Number(lead) > 60) {
      return "Enter a number of days from 0 to 60.";
    }
    await client.setAutomaticBilling({ automatic, leadDays: Number(lead) });
    await onChange();
  };
  return (
    <Form
      title="Bills that come by themselves"
      description="Innkeeper writes a bill before each new period, and what is new is billed at once."
      save={save(true)}
      button={r.automatic ? "Save" : "Turn them on"}
      more={r.automatic ? { button: "Turn them off", save: save(false) } : undefined}
      onClose={onClose}
    >
      <Field
        label="Days before a period begins"
        hint="The bill is to be paid by the first day of the period, or later if you give more time to pay."
        inputMode="numeric"
        autoComplete="off"
        value={lead}
        onChange={(e) => setLead(e.target.value)}
      />
      {!r.automatic && <p className="text-sm font-medium">{atOnce(r.coming)}</p>}
    </Form>
  );
}

/** When customers hear of what renews. */
function Reminders({
  renewals: r,
  onChange,
  onClose,
}: WindowProps & { renewals: ReadRenewalsResponse }) {
  const client = createClient(PriceChangeService, useTransport());
  const [before, setBefore] = useState(String(r.remindDays));
  const [short, setShort] = useState(r.remindShort);
  return (
    <Form
      title="Reminders"
      description="Customers hear by email of what renews, what it costs, and how to end it. France, California and New York ask for it, and the UK from 2027 on."
      save={async () => {
        if (!/^\d{1,2}$/.test(before.trim()) || Number(before) > 90) {
          return "Enter a number of days from 0 to 90.";
        }
        await client.saveReminders({ days: Number(before), short });
        await onChange();
      }}
      onClose={onClose}
    >
      <Field
        label="Days before a period of half a year or more begins"
        hint="0 for no reminder. With 31 to 45, it is right for France and for the American states."
        inputMode="numeric"
        autoComplete="off"
        value={before}
        onChange={(e) => setBefore(e.target.value)}
      />
      <Checkbox
        label="Remind consumers twice a year of what they pay by the month or quarter"
        checked={short}
        onChange={(e) => setShort(e.target.checked)}
      />
    </Form>
  );
}

/** Whether projects whose product has ended are removed by themselves, and when. */
function Removal({ ended, onChange, onClose }: WindowProps & { ended: ListEndedResponse }) {
  const client = createClient(EndingService, useTransport());
  const [remove, setRemove] = useState(ended.remove);
  const [after, setAfter] = useState(String(ended.removeDays));
  return (
    <Form
      title="Projects whose product has ended"
      save={async () => {
        const n = Number(after);
        if (remove && (!/^\d{1,3}$/.test(after.trim()) || n < 7 || n > 365)) {
          return "Enter a number of days from 7 to 365.";
        }
        await client.saveRemoval({ remove, removeDays: remove ? n : ended.removeDays });
        await onChange();
      }}
      onClose={onClose}
    >
      <Checkbox
        label="Remove them after some time"
        hint="Their owners get an email a week before. A last backup is kept for 30 days, from which you can bring a project back."
        checked={remove}
        onChange={(e) => setRemove(e.target.checked)}
      />
      {remove && (
        <Field
          label="Days after the end"
          hint={
            ended.remove
              ? undefined
              : "For those whose product has ended already, they count from today."
          }
          inputMode="numeric"
          autoComplete="off"
          value={after}
          onChange={(e) => setAfter(e.target.value)}
        />
      )}
    </Form>
  );
}
