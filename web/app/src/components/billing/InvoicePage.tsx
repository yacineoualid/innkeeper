// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type InvoiceDetails,
  InvoiceKind,
  InvoiceService,
  InvoiceState,
  PaperFormat,
  PaymentService,
} from "@innkeeper/api";
import {
  Badge,
  Button,
  Card,
  Columns,
  Dialog,
  Field,
  More,
  moreRow,
  Notice,
  PageHead,
  textLink,
} from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useId, useState } from "react";
import { letterName, paperName, stateOf } from "../../lib/billing.ts";
import { errorMessage } from "../../lib/errors.ts";
import { calendarDay, formatTime, sentence } from "../../lib/format.ts";
import { standing } from "../../lib/hostBills.ts";
import { moneyText } from "../../lib/money.ts";
import { saveFile } from "../../lib/saveFile.ts";
import { onTop } from "../../lib/taxes.ts";
import { useWide } from "../../lib/wide.ts";
import { DraftForm } from "./DraftForm.tsx";
import { BillPayments } from "./host/BillPayments.tsx";
import { PaperOf } from "./host/PaperOf.tsx";
import { TakeBack } from "./host/TakeBack.tsx";
import { WhatHappens } from "./host/WhatHappens.tsx";
import { InvoiceTable } from "./InvoiceTable.tsx";
import { MoneyForm } from "./MoneyForm.tsx";

type Window = "issue" | "remove" | "pay" | "credit" | "off" | "send";

/**
 * A bill or a credit note, for whoever wrote it: the paper that it is, and beside it what happened, what comes
 * next, what was paid, and what one can do (ADR-0084).
 */
export function InvoicePage({
  customerId,
  invoiceId,
  canManage = false,
  back,
  onRemoved,
}: {
  /** "gone" for a customer who is. Their bills are still there. */
  customerId: string;
  invoiceId: string;
  canManage?: boolean;
  /** A link to where the bill belongs. */
  back: ReactNode;
  /** The draft was thrown away. */
  onRemoved?: () => Promise<unknown>;
}) {
  const gone = customerId === "gone";
  const queries = useQueryClient();
  const wide = useWide();
  const theirs = useQuery(
    InvoiceService.method.readInvoice,
    { customerId, invoiceId },
    { enabled: !gone },
  );
  const any = useQuery(InvoiceService.method.readAnyInvoice, { invoiceId }, { enabled: gone });
  const { data, error, isPending } = gone ? any : theirs;
  const [window, setWindow] = useState<Window>();
  const [editing, setEditing] = useState(false);
  const { download, downloading, failed } = useDownload(gone ? undefined : customerId, invoiceId);
  const d = data?.details;
  const i = d?.invoice;
  const draft = i?.state === InvoiceState.DRAFT;
  const isOpen = i?.state === InvoiceState.OPEN || i?.state === InvoiceState.OVERDUE;
  const acts = canManage && !gone;
  const done = async () => {
    await queries.invalidateQueries();
    setWindow(undefined);
  };
  const close = () => setWindow(undefined);
  const at = { customerId, invoiceId };
  const happens = d && <WhatHappens details={d} customerId={customerId} canManage={acts} />;
  return (
    <div className="flex flex-col gap-6">
      <PageHead
        title={i ? paperName(i) : "Bill"}
        back={back}
        status={i && <Badge tone={stateOf(i)?.tone ?? "neutral"}>{standing(i).text}</Badge>}
        actions={
          i && (
            <>
              {i.number && (
                <Button
                  busy={downloading === PaperFormat.PDF}
                  onClick={() => void download(PaperFormat.PDF)}
                >
                  Download the PDF
                </Button>
              )}
              {acts && draft && !editing && (
                <>
                  <Button onClick={() => setEditing(true)}>Change…</Button>
                  <Button
                    variant="primary"
                    disabled={d?.missing !== ""}
                    onClick={() => setWindow("issue")}
                  >
                    Issue it…
                  </Button>
                </>
              )}
              {acts && isOpen && (
                <Button variant="primary" onClick={() => setWindow("pay")}>
                  Write a payment down…
                </Button>
              )}
            </>
          )
        }
      >
        {d && <Whose details={d} gone={gone} />}
      </PageHead>
      {(error || failed) && <Notice tone="warning">{error ? errorMessage(error) : failed}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {d && i && (
        <>
          {canManage && d.missing && (
            <Notice tone="warning">It cannot be issued yet. {sentence(d.missing)}</Notice>
          )}
          <Columns
            beside={
              <>
                {wide && happens}
                <BillPayments details={d} customerId={customerId} />
                {d.creditNotes.length > 0 && (
                  <Card title="Credit notes for it">
                    <InvoiceTable invoices={d.creditNotes} label="Credit notes" area="console" />
                  </Card>
                )}
                <Rest
                  details={d}
                  acts={acts}
                  gone={gone}
                  downloading={downloading === PaperFormat.XML}
                  onData={() => void download(PaperFormat.XML)}
                  onOpen={setWindow}
                />
              </>
            }
          >
            {/* On a phone, one comes for that, and not to read the bill. */}
            {!wide && happens}
            {editing ? (
              <DraftForm
                customerId={customerId}
                draft={d}
                onDone={async () => {
                  await queries.invalidateQueries();
                  setEditing(false);
                }}
                onCancel={() => setEditing(false)}
              />
            ) : (
              <PaperOf details={d} />
            )}
          </Columns>
          {window === "pay" && (
            <Dialog open onOpenChange={(to) => !to && close()} title="Write a payment down">
              <MoneyForm
                bare
                customerId={customerId}
                kind="payment"
                invoice={i}
                onDone={done}
                onCancel={close}
              />
            </Dialog>
          )}
          {window === "credit" && (
            <TakeBack details={d} customerId={customerId} onDone={done} onClose={close} />
          )}
          {window === "send" && <Send details={d} at={at} canSend={acts} onClose={close} />}
          {window === "issue" && (
            <Ask
              title="Issue this bill?"
              button="Issue it"
              run={(c) => c.issueInvoice(at)}
              onDone={done}
              onClose={close}
            >
              It gets its number and today's date, and does not change any more. A credit note can
              take it back.
            </Ask>
          )}
          {window === "remove" && (
            <Ask
              title="Throw this draft away?"
              button="Throw it away"
              danger
              run={(c) => c.removeDraft(at)}
              onDone={async () => {
                await onRemoved?.();
                await queries.invalidateQueries();
              }}
              onClose={close}
            >
              It never had a number, so nothing is missing.
            </Ask>
          )}
          {window === "off" && <GiveUp details={d} at={at} onDone={done} onClose={close} />}
        </>
      )}
    </div>
  );
}

/** Whose bill it is, and what is owed for it, in a sentence. */
function Whose({ details: d, gone }: { details: InvoiceDetails; gone: boolean }) {
  const i = d.invoice;
  if (!i) return null;
  const who = gone ? (
    `${i.customerName} (gone)`
  ) : (
    <Link
      to="/console/customers/$customerId"
      params={{ customerId: i.customerId }}
      className={textLink}
    >
      {i.customerName}
    </Link>
  );
  const sum = i.owed && moneyText(i.owed);
  if (i.state === InvoiceState.DRAFT) return <>For {who}. Nobody has got it yet.</>;
  if (i.kind === InvoiceKind.CREDIT_NOTE)
    return (
      <>
        For {who}. It takes back a part of {i.correctsNumber}.
      </>
    );
  if (i.state === InvoiceState.SETTLED) return <>{who} owes nothing for it.</>;
  if (i.movingSince)
    return (
      <>
        {sum} of {who} is on its way since {calendarDay(i.movingSince)}.
      </>
    );
  return i.state === InvoiceState.OVERDUE ? (
    <>
      {who} owes {sum}.
    </>
  ) : (
    <>
      {who} has to pay {sum}
      {i.dueOn && ` by ${calendarDay(i.dueOn)}`}.
    </>
  );
}

/** What one rarely needs, each in a row. */
function Rest({
  details: d,
  acts,
  gone,
  downloading,
  onData,
  onOpen,
}: {
  details: InvoiceDetails;
  acts: boolean;
  gone: boolean;
  downloading: boolean;
  onData: () => void;
  onOpen: (window: Window) => void;
}) {
  const i = d.invoice;
  if (!i) return null;
  const draft = i.state === InvoiceState.DRAFT;
  const note = i.kind === InvoiceKind.CREDIT_NOTE;
  const before = i.kind === InvoiceKind.OPENING;
  const open = i.state === InvoiceState.OPEN || i.state === InvoiceState.OVERDUE;
  const back = d.creditNotes.reduce((sum, n) => sum + (n.gross?.units ?? 0n), 0n);
  const left = (i.gross?.units ?? 0n) - back;
  const times = d.emails.length;
  // The European format knows no taxes of the USA.
  const asData = !!i.number && !d.taxes.some((t) => onTop(t.tax));
  const rows: { title: string; says: string; go: () => void; busy?: boolean }[] = [];
  if (i.number && !gone) {
    rows.push({
      title: acts ? (times > 0 ? "Send it again" : "Send it") : "Emails with it",
      says:
        times === 0
          ? "Not sent by email yet"
          : times === 1
            ? "One email went out about it"
            : `${times} emails went out about it`,
      go: () => onOpen("send"),
    });
  }
  if (asData) {
    rows.push({
      title: "Data for programs (XML)",
      says: "The same bill, for bookkeeping",
      go: onData,
      busy: downloading,
    });
  }
  if (acts && !draft && !note && !before && left > 0n) {
    rows.push({
      title: "Take it back…",
      says: "All of it, or a part. They get a credit note",
      go: () => onOpen("credit"),
    });
  }
  if (acts && open) {
    rows.push({
      title: "Give it up…",
      says: "Nobody is asked for it any more",
      go: () => onOpen("off"),
    });
  }
  if (acts && draft) {
    rows.push({
      title: "Throw it away…",
      says: "It never had a number",
      go: () => onOpen("remove"),
    });
  }
  if (rows.length === 0) return null;
  return (
    <ul
      aria-label="What else you can do"
      className="divide-y divide-line rounded-xl border border-line bg-surface px-5 py-1"
    >
      {rows.map((r) => (
        <li key={r.title}>
          <button type="button" disabled={r.busy} onClick={r.go} className={moreRow}>
            <More title={r.title}>{r.says}</More>
          </button>
        </li>
      ))}
    </ul>
  );
}

function useDownload(customerId: string | undefined, invoiceId: string) {
  const client = createClient(InvoiceService, useTransport());
  const [downloading, setDownloading] = useState<PaperFormat>();
  const [failed, setFailed] = useState<string>();
  async function download(format: PaperFormat) {
    setDownloading(format);
    setFailed(undefined);
    try {
      const { paper } = customerId
        ? await client.readPaper({ customerId, invoiceId, format })
        : await client.readAnyPaper({ invoiceId, format });
      if (paper) saveFile(paper.name, paper.type, paper.content);
    } catch (e) {
      setFailed(errorMessage(e));
    } finally {
      setDownloading(undefined);
    }
  }
  return { download, downloading, failed };
}

/** Asks before something that does not change any more. */
function Ask({
  title,
  button,
  danger = false,
  run,
  onDone,
  onClose,
  children,
}: {
  title: string;
  button: string;
  danger?: boolean;
  run: (client: ReturnType<typeof createClient<typeof InvoiceService>>) => Promise<unknown>;
  onDone: () => Promise<unknown>;
  onClose: () => void;
  children: ReactNode;
}) {
  const client = createClient(InvoiceService, useTransport());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function go() {
    setBusy(true);
    setError(undefined);
    try {
      await run(client);
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(to) => !to && !busy && onClose()}
      title={title}
      description={children}
      footer={
        <>
          <Button variant={danger ? "danger" : "primary"} busy={busy} onClick={() => void go()}>
            {button}
          </Button>
          <Button onClick={onClose} disabled={busy}>
            Cancel
          </Button>
        </>
      }
    >
      {error && <Notice tone="danger">{error}</Notice>}
    </Dialog>
  );
}

interface At {
  customerId: string;
  invoiceId: string;
}

/** To whom the paper went by email, and once more. */
function Send({
  details: d,
  at,
  canSend,
  onClose,
}: {
  details: InvoiceDetails;
  at: At;
  canSend: boolean;
  onClose: () => void;
}) {
  const client = createClient(InvoiceService, useTransport());
  const queries = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function send() {
    setBusy(true);
    setError(undefined);
    try {
      await client.sendInvoice(at);
      await queries.invalidateQueries();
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
      title="Sent by email"
      footer={
        <>
          {canSend && (
            <Button variant="primary" busy={busy} onClick={() => void send()}>
              {d.emails.length > 0 ? "Send it again" : "Send it"}
            </Button>
          )}
          <Button onClick={onClose} disabled={busy}>
            Close
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3 text-sm">
        {d.emails.length === 0 ? (
          <p>
            Not yet. Without an email relay in the settings, download the PDF and send it yourself.
          </p>
        ) : (
          <ul aria-label="Emails" className="divide-y divide-line">
            {d.emails.map((e) => (
              <li
                key={`${e.address} ${e.askedAt?.seconds}`}
                className="py-2 [overflow-wrap:anywhere]"
              >
                <span className="block font-medium">{e.address}</span>
                <span className="text-fg-muted">
                  {e.letter
                    ? `${sentence(letterName(e.letter)).slice(0, -1)}, `
                    : "With the bill, "}
                  {e.sentAt ? formatTime(e.sentAt) : "on its way"}
                </span>
                {e.problem && <span className="block text-danger-fg">{sentence(e.problem)}</span>}
              </li>
            ))}
          </ul>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Dialog>
  );
}

/** Nobody is asked for the money any more. */
function GiveUp({
  details: d,
  at,
  onDone,
  onClose,
}: {
  details: InvoiceDetails;
  at: At;
  onDone: () => Promise<unknown>;
  onClose: () => void;
}) {
  const id = useId();
  const client = createClient(PaymentService, useTransport());
  const [why, setWhy] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const i = d.invoice;
  return (
    <Dialog
      open
      onOpenChange={(to) => !to && !busy && onClose()}
      title="Give it up?"
      description={
        <>
          Nobody is asked for {i?.owed && moneyText(i.owed)} any more. The bill stays as it is.
          Whether you get the tax back that you paid for it is a question for your tax adviser.
          {i?.kind === InvoiceKind.OPENING &&
            " If the bill was wrong, correct it in the program that wrote it."}
        </>
      }
      footer={
        <>
          <Button type="submit" form={id} variant="danger" busy={busy}>
            Give it up
          </Button>
          <Button onClick={onClose} disabled={busy}>
            Cancel
          </Button>
        </>
      }
    >
      <form
        id={id}
        aria-label="Give it up"
        noValidate
        className="flex flex-col gap-4"
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          setError(undefined);
          try {
            await client.writeOff({ ...at, why });
            await onDone();
          } catch (e) {
            setError(errorMessage(e));
            setBusy(false);
          }
        }}
      >
        <Field
          label="Why"
          hint="For your books."
          maxLength={300}
          value={why}
          onChange={(e) => setWhy(e.target.value)}
        />
        {error && <Notice tone="danger">{error}</Notice>}
      </form>
    </Dialog>
  );
}
