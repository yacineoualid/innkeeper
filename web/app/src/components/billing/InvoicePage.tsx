// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type InvoiceDetails,
  InvoiceKind,
  type InvoiceLine,
  InvoiceService,
  InvoiceState,
  LateStep,
  type Money,
  type Party,
  PaymentService,
} from "@innkeeper/api";
import { Badge, Button, Card, Checkbox, Field, Notice, TextArea } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { type FormEvent, type ReactNode, useState } from "react";
import { letterName, owedText, paperName, stateOf } from "../../lib/billing.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate, formatTime, sentence } from "../../lib/format.ts";
import { decimalText, moneyText, parseAmount } from "../../lib/money.ts";
import { countryName, lineRate, onTop, rateText, taxText } from "../../lib/taxes.ts";
import { DraftForm } from "./DraftForm.tsx";
import { HowToPay } from "./HowToPay.tsx";
import { InvoiceTable } from "./InvoiceTable.tsx";
import { MoneyForm } from "./MoneyForm.tsx";
import { PaperButtons } from "./PaperButtons.tsx";
import { PayTries } from "./PayTries.tsx";

/** A bill or a credit note, with what the staff can do about it (ADR-0047). */
export function InvoicePage({
  customerId,
  invoiceId,
  area,
  canManage = false,
  back,
  onRemoved,
}: {
  customerId: string;
  invoiceId: string;
  area: "console" | "panel";
  canManage?: boolean;
  /** A link to where the bill belongs. */
  back: ReactNode;
  /** The draft was thrown away. */
  onRemoved?: () => Promise<unknown>;
}) {
  // The bills of a customer who is gone are still there, for the staff.
  const gone = area === "console" && customerId === "gone";
  const theirs = useQuery(
    InvoiceService.method.readInvoice,
    { customerId, invoiceId },
    { enabled: !gone },
  );
  const any = useQuery(InvoiceService.method.readAnyInvoice, { invoiceId }, { enabled: gone });
  const { data, error, isPending } = gone ? any : theirs;
  const d = data?.details;
  const i = d?.invoice;
  const state = i && stateOf(i);
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        {back}
        <h1 className="flex flex-wrap items-center gap-3 text-2xl font-semibold">
          {i ? paperName(i) : "Bill"}
          {state && <Badge tone={state.tone}>{state.label}</Badge>}
        </h1>
        {i && <p className="text-fg-muted">{owedText(i)}.</p>}
      </div>
      {i?.number && (
        <PaperButtons
          customerId={gone ? undefined : customerId}
          invoiceId={i.id}
          data={!d?.taxes.some((t) => onTop(t.tax))}
        />
      )}
      {error && <Notice tone="warning">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {d && i && (
        <>
          {canManage && d.missing && (
            <Notice tone="warning">It cannot be issued yet. {sentenceOf(d.missing)}</Notice>
          )}
          <Paper details={d} />
          {area === "panel" && <HowToPay details={d} customerId={customerId} />}
          {canManage && !gone && (
            <Actions details={d} customerId={customerId} onRemoved={onRemoved} />
          )}
          {area === "console" && <PayTries details={d} />}
          {area === "console" && !gone && i.number && (
            <Emails details={d} customerId={customerId} canSend={canManage} />
          )}
          {d.creditNotes.length > 0 && (
            <Card title="Credit notes for it">
              <InvoiceTable invoices={d.creditNotes} label="Credit notes" area={area} />
            </Card>
          )}
        </>
      )}
    </div>
  );
}

const sentenceOf = (text: string) => `${text.charAt(0).toUpperCase()}${text.slice(1)}.`;

function Paper({ details: d }: { details: InvoiceDetails }) {
  const i = d.invoice;
  const credit = i?.kind === InvoiceKind.CREDIT_NOTE;
  // What another program wrote has its taxes there (ADR-0071).
  const before = i?.kind === InvoiceKind.OPENING;
  return (
    <Card title={credit ? "What it takes back" : "What it is for"}>
      <div className="flex flex-col gap-5">
        {before && (
          <p className="max-w-prose text-sm">
            This is what was still to be paid of the bill {i.number}, which was written before this
            panel was there. It is no new bill: that one has the taxes.
          </p>
        )}
        <div className="grid grid-cols-1 gap-4 text-sm sm:grid-cols-2">
          <PartyText title="From" party={d.parties?.seller} />
          <PartyText title="To" party={d.parties?.buyer} />
        </div>
        <dl className="grid gap-x-6 gap-y-1 text-sm sm:grid-cols-[max-content_1fr]">
          {i?.issuedOn && (
            <>
              <dt className="text-fg-muted">Date</dt>
              <dd>{formatDate(i.issuedOn)}</dd>
            </>
          )}
          {i?.dueOn && (
            <>
              <dt className="text-fg-muted">To be paid by</dt>
              <dd>{formatDate(i.dueOn)}</dd>
            </>
          )}
          {i?.reference && (
            <>
              <dt className="text-fg-muted">Reference for the transfer</dt>
              <dd className="font-mono">{i.reference}</dd>
            </>
          )}
          {i?.correctsNumber && (
            <>
              <dt className="text-fg-muted">For the bill</dt>
              <dd>{i.correctsNumber}</dd>
            </>
          )}
        </dl>
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead>
              <tr className="border-b border-line text-start text-fg-muted">
                <th scope="col" className="py-2 pe-4 text-start font-medium">
                  What
                </th>
                {!before && (
                  <>
                    <th scope="col" className="py-2 pe-4 text-end font-medium">
                      How many
                    </th>
                    <th scope="col" className="py-2 pe-4 text-end font-medium">
                      Tax
                    </th>
                  </>
                )}
                <th scope="col" className="py-2 text-end font-medium">
                  {before ? "Open" : "Without tax"}
                </th>
              </tr>
            </thead>
            <tbody>
              {d.lines.map((l, n) => (
                // biome-ignore lint/suspicious/noArrayIndexKey: the lines of a bill stay where they are
                <tr key={n} className="border-b border-line align-top">
                  <td className="py-2 pe-4">
                    <span className="break-words">{l.description}</span>
                    {l.from && l.to && (
                      <span className="block text-fg-muted">
                        {formatDate(l.from)} to {formatDate(l.to)}
                      </span>
                    )}
                  </td>
                  {!before && (
                    <>
                      <td className="py-2 pe-4 text-end tabular-nums">{l.quantity}</td>
                      <td className="py-2 pe-4 text-end tabular-nums">
                        {lineRate(d.taxes[l.tax - 1])}
                      </td>
                    </>
                  )}
                  <td className="py-2 text-end tabular-nums">{l.net && moneyText(l.net)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        <dl className="ms-auto grid grid-cols-[1fr_max-content] gap-x-6 gap-y-1 text-sm">
          {!before && <Sum label="Without tax" amount={i?.net} />}
          {d.taxes.flatMap((t) =>
            t.places.map((p) => (
              <Sum
                key={`${p.place}${p.rate}${t.net?.units}`}
                label={`${p.place} ${p.rate}% on ${p.on && moneyText(p.on)}`}
                amount={p.amount}
              />
            )),
          )}
          {d.taxes.map((t) =>
            t.tax && t.amount && t.amount.units > 0n && t.places.length === 0 ? (
              <Sum
                key={`${t.tax.country}${t.tax.rate}${t.tax.name}`}
                label={`${rateText(t.tax.rate)} ${t.tax.name} on ${t.net && moneyText(t.net)}`}
                amount={t.amount}
              />
            ) : null,
          )}
          <Sum label={credit ? "Taken back" : "To pay"} amount={i?.gross} strong />
          {i && i.state !== InvoiceState.DRAFT && !credit && i.owed?.units !== i.gross?.units && (
            <Sum label="Still owed" amount={i.owed} />
          )}
        </dl>
        {d.homeTax && (
          <p className="text-sm text-fg-muted">
            The tax is {moneyText(d.homeTax)}, at the rate {d.homeRate} of the European Central Bank
            {d.homeRateOn && ` of ${formatDate(d.homeRateOn)}`}.
          </p>
        )}
        {d.taxes.map((t) =>
          t.tax && t.amount?.units === 0n && !onTop(t.tax) ? (
            <p key={t.tax.kind} className="text-sm text-fg-muted">
              {d.parties?.exemptNote || taxText(t.tax)}
            </p>
          ) : null,
        )}
        {d.note && <p className="text-sm whitespace-pre-line">{d.note}</p>}
      </div>
    </Card>
  );
}

function Sum({ label, amount, strong }: { label: string; amount?: Money; strong?: boolean }) {
  return (
    <>
      <dt className={strong ? "font-semibold" : "text-fg-muted"}>{label}</dt>
      <dd className={`text-end tabular-nums ${strong ? "font-semibold" : ""}`}>
        {amount && moneyText(amount)}
      </dd>
    </>
  );
}

function PartyText({ title, party: p }: { title: string; party?: Party }) {
  const a = p?.address;
  return (
    <div>
      <h3 className="text-fg-muted">{title}</h3>
      {p ? (
        <>
          <p className="font-medium">{p.name}</p>
          {p.tradeName && <p>{p.tradeName}</p>}
          {a?.lines.map((l) => (
            <p key={l}>{l}</p>
          ))}
          <p>{[a?.postcode, a?.city, a?.region].filter(Boolean).join(" ")}</p>
          <p>{a && countryName(a.country)}</p>
          {p.taxNumber && <p>Tax number {p.taxNumber}</p>}
        </>
      ) : (
        <p>Not known yet</p>
      )}
    </div>
  );
}

/** To whom the paper went by email, and what went wrong. */
function Emails({
  details: d,
  customerId,
  canSend,
}: {
  details: InvoiceDetails;
  customerId: string;
  canSend: boolean;
}) {
  const transport = useTransport();
  const queries = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function send() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(InvoiceService, transport).sendInvoice({
        customerId,
        invoiceId: d.invoice?.id ?? "",
      });
      await queries.invalidateQueries();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card title="Sent by email">
      <div className="flex flex-col gap-3 text-sm">
        {d.emails.length === 0 && (
          <p className="text-fg-muted">
            Not yet. Without an email relay in the settings, download the PDF and send it yourself.
          </p>
        )}
        {d.emails.length > 0 && (
          <ul aria-label="Emails" className="flex flex-col gap-1">
            {d.emails.map((e) => (
              <li key={`${e.address} ${e.askedAt?.seconds}`} className="break-words">
                {e.letter !== LateStep.UNSPECIFIED && (
                  <span className="text-fg-muted">
                    {sentence(letterName(e.letter)).slice(0, -1)} about it being late:{" "}
                  </span>
                )}
                {e.address}
                {e.sentAt ? `, ${formatTime(e.sentAt)}` : ", on its way"}
                {e.problem && <span className="text-danger-fg">: {e.problem}</span>}
              </li>
            ))}
          </ul>
        )}
        {canSend && (
          <div>
            <Button busy={busy} onClick={() => void send()}>
              {d.emails.length > 0 ? "Send it again" : "Send it"}
            </Button>
          </div>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}

type Doing = "edit" | "issue" | "remove" | "pay" | "credit" | "off";

function Actions({
  details: d,
  customerId,
  onRemoved,
}: {
  details: InvoiceDetails;
  customerId: string;
  onRemoved?: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const queries = useQueryClient();
  const [doing, setDoing] = useState<Doing>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [why, setWhy] = useState("");
  const i = d.invoice;
  if (!i || i.kind === InvoiceKind.CREDIT_NOTE) return null;
  const before = i.kind === InvoiceKind.OPENING;
  const isDraft = i.state === InvoiceState.DRAFT;
  const isOpen = i.state === InvoiceState.OPEN || i.state === InvoiceState.OVERDUE;
  const back = d.creditNotes.reduce((sum, n) => sum + (n.gross?.units ?? 0n), 0n);
  const left = (i.gross?.units ?? 0n) - back;
  const invoices = createClient(InvoiceService, transport);
  const at = { customerId, invoiceId: i.id };

  async function run(what: () => Promise<unknown>, after?: () => Promise<unknown>) {
    setBusy(true);
    setError(undefined);
    try {
      await what();
      await (after ? after() : queries.invalidateQueries());
      setDoing(undefined);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const cancel = (
    <Button onClick={() => setDoing(undefined)} disabled={busy}>
      Cancel
    </Button>
  );

  return (
    <Card title="What you can do">
      <div className="flex flex-col gap-4">
        {!doing && (
          <div className="flex flex-wrap gap-2">
            {isDraft && (
              <>
                <Button
                  variant="primary"
                  disabled={d.missing !== ""}
                  onClick={() => setDoing("issue")}
                >
                  Issue it…
                </Button>
                <Button onClick={() => setDoing("edit")}>Change…</Button>
                <Button onClick={() => setDoing("remove")}>Throw away…</Button>
              </>
            )}
            {isOpen && <Button onClick={() => setDoing("pay")}>Write a payment down…</Button>}
            {!isDraft && !before && left > 0n && (
              <Button onClick={() => setDoing("credit")}>Take it back…</Button>
            )}
            {isOpen && <Button onClick={() => setDoing("off")}>Give it up…</Button>}
            {!isDraft && !isOpen && (before || left <= 0n) && (
              <p className="text-sm text-fg-muted">
                {before
                  ? "Nothing any more: it is settled."
                  : "Nothing any more: all of it was taken back."}
              </p>
            )}
          </div>
        )}
        {doing === "edit" && (
          <DraftForm
            customerId={customerId}
            draft={d}
            onDone={async () => {
              await queries.invalidateQueries();
              setDoing(undefined);
            }}
            onCancel={() => setDoing(undefined)}
          />
        )}
        {doing === "issue" && (
          <Notice tone="info" title="Issue this bill?">
            <div className="flex flex-col gap-3">
              <p>
                It gets its number and today's date, and does not change any more. A credit note can
                take it back.
              </p>
              <div className="flex flex-wrap gap-2">
                <Button
                  variant="primary"
                  busy={busy}
                  onClick={() => void run(() => invoices.issueInvoice(at))}
                >
                  Issue it
                </Button>
                {cancel}
              </div>
            </div>
          </Notice>
        )}
        {doing === "remove" && (
          <Notice tone="warning" title="Throw this draft away?">
            <div className="flex flex-wrap gap-2">
              <Button
                variant="danger"
                busy={busy}
                onClick={() => void run(() => invoices.removeDraft(at), onRemoved)}
              >
                Throw it away
              </Button>
              {cancel}
            </div>
          </Notice>
        )}
        {doing === "pay" && (
          <MoneyForm
            customerId={customerId}
            kind="payment"
            invoice={i}
            onDone={async () => {
              await queries.invalidateQueries();
              setDoing(undefined);
            }}
            onCancel={() => setDoing(undefined)}
          />
        )}
        {doing === "credit" && (
          <CreditForm
            details={d}
            customerId={customerId}
            onDone={async () => {
              await queries.invalidateQueries();
              setDoing(undefined);
            }}
            onCancel={() => setDoing(undefined)}
          />
        )}
        {doing === "off" && (
          <form
            aria-label="Give it up"
            noValidate
            className="flex flex-col gap-3 rounded-md border border-line p-3"
            onSubmit={(e) => {
              e.preventDefault();
              void run(() => createClient(PaymentService, transport).writeOff({ ...at, why }));
            }}
          >
            <p className="text-sm">
              Nobody is asked for {i.owed && moneyText(i.owed)} any more. The bill stays as it is.
              Whether you get the tax back that you paid for it is a question for your tax adviser.
              {before && " If the bill was wrong, correct it in the program that wrote it."}
            </p>
            <Field
              label="Why"
              hint="For your books."
              maxLength={300}
              value={why}
              onChange={(e) => setWhy(e.target.value)}
            />
            <div className="flex flex-wrap gap-2">
              <Button type="submit" variant="danger" busy={busy}>
                Give it up
              </Button>
              {cancel}
            </div>
          </form>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}

/** What a line costs with its tax, roughly: the most that a field for it begins with. */
function grossOf(d: InvoiceDetails, l: InvoiceLine): bigint {
  const net = l.net?.units ?? 0n;
  const rate = BigInt(d.taxes[l.tax - 1]?.tax?.rate ?? 0);
  return (net * (10000n + rate) + 5000n) / 10000n;
}

function CreditForm({
  details: d,
  customerId,
  onDone,
  onCancel,
}: {
  details: InvoiceDetails;
  customerId: string;
  onDone: () => Promise<unknown>;
  onCancel: () => void;
}) {
  const transport = useTransport();
  const [all, setAll] = useState(true);
  const decimals = d.invoice?.gross?.decimals ?? 2;
  const currency = d.invoice?.gross?.currency ?? "";
  const [amounts, setAmounts] = useState<string[]>(() => d.lines.map(() => ""));
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function save(event: FormEvent) {
    event.preventDefault();
    const lines = [];
    if (!all) {
      for (const [n, text] of amounts.entries()) {
        if (!text.trim()) continue;
        const units = parseAmount(text, decimals);
        if (!units) return setError(`Line ${n + 1}: enter how much comes back, or nothing.`);
        lines.push({ line: n + 1, amount: { units, currency, decimals } });
      }
      if (lines.length === 0) return setError("Enter how much of a line comes back.");
    }
    setBusy(true);
    setError(undefined);
    try {
      await createClient(InvoiceService, transport).creditInvoice({
        customerId,
        invoiceId: d.invoice?.id ?? "",
        lines,
        reason,
      });
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <form
      onSubmit={save}
      noValidate
      aria-label="Take it back"
      className="flex flex-col gap-4 rounded-md border border-line p-3"
    >
      <p className="text-sm">
        A credit note with a number of its own takes the bill back. What the customer paid for it is
        their credit then: it pays their next bill, or you pay it out.
      </p>
      <Checkbox
        label="All that is left of it"
        checked={all}
        onChange={(e) => setAll(e.target.checked)}
      />
      {!all &&
        d.lines.map((l, n) => (
          <Field
            // biome-ignore lint/suspicious/noArrayIndexKey: the lines of a bill stay where they are
            key={n}
            label={`Back for ${l.description}`}
            hint={`In ${currency}, with its tax. The line is ${decimalText(grossOf(d, l), decimals)}.`}
            inputMode="decimal"
            autoComplete="off"
            value={amounts[n] ?? ""}
            onChange={(e) => setAmounts(amounts.map((a, o) => (o === n ? e.target.value : a)))}
          />
        ))}
      <TextArea
        label="Why"
        hint="The customer reads it on the credit note."
        rows={2}
        maxLength={500}
        value={reason}
        onChange={(e) => setReason(e.target.value)}
      />
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="danger" busy={busy}>
          Write the credit note
        </Button>
        <Button onClick={onCancel} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
