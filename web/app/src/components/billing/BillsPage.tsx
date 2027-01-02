// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Invoice, InvoiceService } from "@innkeeper/api";
import {
  Button,
  cx,
  Door,
  EmptyState,
  Field,
  Notice,
  PageHead,
  SegmentedControl,
  Thing,
  Things,
  thingLink,
} from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { ReceiptText } from "lucide-react";
import { useState } from "react";
import { useAsked } from "../../lib/asked.ts";
import { paperName } from "../../lib/billing.ts";
import { useDebounced } from "../../lib/debounce.ts";
import { errorMessage } from "../../lib/errors.ts";
import { calendarDay } from "../../lib/format.ts";
import {
  type BillPart,
  billParts,
  owedText,
  type Standing,
  standing,
} from "../../lib/hostBills.ts";
import { signedGross, whatFor } from "../../lib/ownBills.ts";
import { useWide } from "../../lib/wide.ts";
import { PickCustomer } from "../customers/PickCustomer.tsx";
import { CountryRuleNotice } from "./CountryRule.tsx";
import { HowBillsAreMade } from "./host/HowBillsAreMade.tsx";

/** The bills of all customers: what is owed, then each with who, for what, and how it stands (ADR-0084). */
export function BillsPage({ canManage }: { canManage: boolean }) {
  const transport = useTransport();
  const wide = useWide();
  const counts = useQuery(InvoiceService.method.countInvoices, {});
  const [part, setPart] = useState<BillPart>("all");
  const [typed, setTyped] = useState("");
  const search = useDebounced(typed.trim(), 250);
  const state = billParts.find((p) => p.id === part)?.state ?? 0;
  const first = useQuery(InvoiceService.method.listAllInvoices, { state, search });
  // The pages after the first, for this part and these words.
  const [more, setMore] = useState<{ of: string; invoices: Invoice[]; more: boolean }>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [window, setWindow] = useState<"how" | "write">();
  // Not "bill": that is for the page of the customer, to which the window leads.
  useAsked("whose-bill", () => setWindow("write"), canManage);
  const of = `${state} ${search}`;
  const rest = more?.of === of ? more : undefined;
  const invoices = [...(first.data?.invoices ?? []), ...(rest?.invoices ?? [])];
  const hasMore = rest ? rest.more : (first.data?.more ?? false);

  async function load() {
    const last = invoices.at(-1);
    if (!last) return;
    setBusy(true);
    setError(undefined);
    try {
      const next = await createClient(InvoiceService, transport).listAllInvoices({
        state,
        search,
        after: last.id,
      });
      setMore({ of, invoices: [...(rest?.invoices ?? []), ...next.invoices], more: next.more });
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  const n = counts.data;
  const empty = n?.all === 0;
  return (
    <div className="flex flex-col gap-5">
      <PageHead
        title="Bills"
        actions={
          <>
            <Button onClick={() => setWindow("how")}>How bills are made</Button>
            {canManage && (
              <Button variant="primary" onClick={() => setWindow("write")}>
                Write a bill
              </Button>
            )}
          </>
        }
      >
        {n && !empty && owedText(n.owed)}
      </PageHead>
      <CountryRuleNotice />
      {(first.error ?? counts.error) && (
        <Notice tone="danger">{errorMessage(first.error ?? counts.error)}</Notice>
      )}
      {empty && (
        <EmptyState icon={<ReceiptText size={28} />} title="No bills yet">
          One comes by itself once a customer has something that costs money, if that is turned on
          under Renewals. Or you write one.
        </EmptyState>
      )}
      {n && !empty && (
        <div className="flex flex-wrap items-end justify-between gap-3">
          <SegmentedControl
            legend="Which bills"
            hideLegend
            name="which"
            value={part}
            onChange={setPart}
            options={billParts.map((p) => ({
              value: p.id,
              label: p.label,
              // How many there are in all is no news.
              aside: p.id !== "all" && (
                <span className="font-normal text-fg-muted tabular-nums">{p.n(n)}</span>
              ),
            }))}
          />
          <div className="min-w-52 flex-[0_1_19rem]">
            <Field
              label="Find a bill"
              type="search"
              placeholder="A number, or a customer"
              autoComplete="off"
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
            />
          </div>
        </div>
      )}
      {first.isPending && <p className="text-fg-muted">Loading…</p>}
      {!empty && first.data && invoices.length === 0 && (
        <p className="text-fg-muted">
          {search ? "No bill is like that." : part === "late" ? "No bill is late." : "None."}
        </p>
      )}
      {invoices.length > 0 && (wide ? <Table all={invoices} /> : <List all={invoices} />)}
      {error && <Notice tone="danger">{error}</Notice>}
      {invoices.length > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-3 text-sm text-fg-muted">
          <p>
            {invoices.length}
            {part === "all" && !search && n ? ` of ${n.all.toLocaleString("en")}` : ""}, the newest
            first
          </p>
          {hasMore && (
            <Button busy={busy} onClick={() => void load()}>
              Show more
            </Button>
          )}
        </div>
      )}
      {window === "how" && (
        <HowBillsAreMade canManage={canManage} onClose={() => setWindow(undefined)} />
      )}
      {window === "write" && (
        <PickCustomer
          title="Who is the bill for?"
          part="bills"
          asked={{ open: "bill" }}
          onClose={() => setWindow(undefined)}
        />
      )}
    </div>
  );
}

const tones: Record<Standing["tone"], string> = {
  bad: "font-semibold text-danger-fg",
  yours: "font-semibold",
  quiet: "text-fg-muted",
};

function How({ invoice }: { invoice: Invoice }) {
  const { text, tone } = standing(invoice);
  return <span className={cx("whitespace-nowrap", tones[tone])}>{text}</span>;
}

const toBill = (i: Invoice) =>
  ({
    to: "/console/bills/$customerId/$invoiceId",
    params: { customerId: i.customerId || "gone", invoiceId: i.id },
  }) as const;

/** What a bill is called in the list, where each stands below the other: its number says what it is. */
const shortName = (i: Invoice) => i.number || "A draft";

/** The lists of the staff stay dense: a line for each. */
function Table({ all }: { all: Invoice[] }) {
  return (
    <div className="overflow-x-auto rounded-xl border border-line bg-surface px-5 pt-1 pb-2 text-sm">
      <table className="w-full border-collapse">
        <caption className="sr-only">Bills</caption>
        <thead>
          <tr>
            {["Bill", "Who", "For", "From", "How it stands", "Amount"].map((h) => (
              <th
                key={h}
                scope="col"
                className={cx(
                  "h-10 pe-4 font-medium whitespace-nowrap text-fg-muted last:pe-0",
                  h === "Amount" ? "text-end" : "text-start",
                )}
              >
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody className="divide-y divide-line border-t border-line">
          {all.map((i) => (
            <tr key={i.id}>
              <th scope="row" className="py-1.5 pe-4 text-start font-normal whitespace-nowrap">
                <Link
                  {...toBill(i)}
                  className="font-semibold underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
                >
                  <span>{shortName(i)}</span>
                  {!i.number && <span className="sr-only"> for {i.customerName}</span>}
                </Link>
              </th>
              <td className="py-1.5 pe-4">
                <span className="flex items-center gap-2.5">
                  <Door name={i.customerName} size="sm" quiet />
                  <span className="[overflow-wrap:anywhere]">
                    {i.customerName}
                    {!i.customerId && <span className="text-fg-muted"> (gone)</span>}
                  </span>
                </span>
              </td>
              <td className="py-1.5 pe-4 text-fg-muted [overflow-wrap:anywhere]">{whatFor(i)}</td>
              <td className="py-1.5 pe-4 whitespace-nowrap text-fg-muted">
                {i.issuedOn && calendarDay(i.issuedOn)}
              </td>
              <td className="py-1.5 pe-4">
                <How invoice={i} />
              </td>
              <td className="py-1.5 text-end whitespace-nowrap tabular-nums">{signedGross(i)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** On a phone: who and how much, and what is to know of it below. */
function List({ all }: { all: Invoice[] }) {
  return (
    <Things label="Bills">
      {all.map((i) => (
        <Thing
          key={i.id}
          icon={<Door name={i.customerName} quiet />}
          title={
            <Link {...toBill(i)} className={thingLink}>
              {i.customerName}
              <span className="sr-only">, {paperName(i)}</span>
            </Link>
          }
          actions={
            <span className="pointer-events-none font-semibold whitespace-nowrap tabular-nums">
              {signedGross(i)}
            </span>
          }
        >
          <How invoice={i} />
          {i.issuedOn && ` · ${calendarDay(i.issuedOn)}`}
        </Thing>
      ))}
    </Things>
  );
}
