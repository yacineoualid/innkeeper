// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Invoice, InvoiceKind, InvoiceService, PaperFormat } from "@innkeeper/api";
import { cx, Notice, SegmentedControl, SelectField } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Check, CircleAlert, Clock, Download } from "lucide-react";
import { useState } from "react";
import { paperName } from "../../../lib/billing.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { calendarDay } from "../../../lib/format.ts";
import { moneyText } from "../../../lib/money.ts";
import { type BillLook, lookOf, sumOf, whatFor, yearOf, yearsOf } from "../../../lib/ownBills.ts";
import { saveFile } from "../../../lib/saveFile.ts";

const looks = {
  good: { Icon: Check, color: "text-success-fg" },
  bad: { Icon: CircleAlert, color: "text-danger-fg font-medium" },
  wait: { Icon: Clock, color: "text-fg-muted" },
} as const;

/** How many years are beside each other. More are in a list. */
const atOnce = 4;

/** A year of somebody's bills, with the paper of each. */
export function BillList({ customerId, invoices }: { customerId: string; invoices: Invoice[] }) {
  const years = yearsOf(invoices);
  const [chosen, setChosen] = useState<number>();
  const year = chosen !== undefined && years.includes(chosen) ? chosen : years[0];
  const shown = invoices.filter((i) => yearOf(i) === year);
  const { busy, error, download } = useDownload(customerId);
  // Somebody can have bought from two firms, one after the other (ADR-0069).
  const several = new Set(shown.map((i) => i.sellerId)).size > 1;
  return (
    <section
      aria-label="Your bills"
      className="rounded-xl border border-line bg-surface px-4 py-4 sm:px-5"
    >
      <div className="flex flex-wrap items-center justify-between gap-3 pb-3">
        <h2 className="text-lg font-semibold">
          {year}:{" "}
          {sumOf(shown)
            .map((m) => moneyText(m))
            .join(" and ")}
        </h2>
        {years.length > 1 &&
          (years.length <= atOnce ? (
            <SegmentedControl
              legend="Year"
              hideLegend
              name="year"
              options={years.map((y) => ({ value: String(y), label: String(y) }))}
              value={String(year)}
              onChange={(y) => setChosen(Number(y))}
            />
          ) : (
            <SelectField
              label="Year"
              value={String(year)}
              onChange={(e) => setChosen(Number(e.target.value))}
            >
              {years.map((y) => (
                <option key={y}>{y}</option>
              ))}
            </SelectField>
          ))}
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
      <ul
        aria-label={`Bills of ${year}`}
        className="@container divide-y divide-line border-t border-line text-sm"
      >
        {shown.map((i) => (
          <li
            key={i.id}
            className="grid grid-cols-[minmax(0,1fr)_auto_2.75rem] items-center gap-x-3 py-2.5 @min-[33rem]:grid-cols-[7.5rem_minmax(0,1fr)_auto_minmax(4.5rem,auto)_2.75rem]"
          >
            <div className="min-w-0">
              <Link
                to="/panel/bills/$customerId/$invoiceId"
                params={{ customerId: i.customerId || customerId, invoiceId: i.id }}
                className="font-semibold underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
              >
                {/* The year stands above them. */}
                {i.issuedOn && calendarDay(i.issuedOn, timestampDate(i.issuedOn))}
                <span className="sr-only">: {paperName(i)}</span>
              </Link>
              <span aria-hidden className="block text-xs text-fg-muted">
                {i.number}
              </span>
            </div>
            <span className="col-start-1 row-start-2 min-w-0 text-fg-muted [overflow-wrap:anywhere] @min-[33rem]:col-start-2 @min-[33rem]:row-start-1">
              {whatFor(i)}
              {several && ` · ${i.sellerName}`}
            </span>
            <span className="col-start-2 row-start-2 justify-self-end @min-[33rem]:col-start-3 @min-[33rem]:row-start-1">
              <Look look={lookOf(i)} />
            </span>
            <span className="col-start-2 row-start-1 text-end font-semibold whitespace-nowrap tabular-nums @min-[33rem]:col-start-4">
              {i.gross &&
                moneyText(
                  i.kind === InvoiceKind.CREDIT_NOTE
                    ? { ...i.gross, units: -i.gross.units }
                    : i.gross,
                )}
            </span>
            <button
              type="button"
              aria-label={`Download ${paperName(i)}`}
              disabled={busy !== undefined}
              onClick={() => void download(i.id)}
              className={cx(
                "col-start-3 row-span-2 row-start-1 grid size-11 place-items-center rounded-md text-fg-muted hover:bg-track hover:text-fg focus-visible:outline-2 focus-visible:outline-focus disabled:opacity-60 @min-[33rem]:col-start-5 @min-[33rem]:row-span-1",
                busy === i.id && "animate-pulse",
              )}
            >
              <Download aria-hidden size={19} />
            </button>
          </li>
        ))}
      </ul>
    </section>
  );
}

function Look({ look }: { look: BillLook | undefined }) {
  if (!look) return null;
  const { Icon, color } = looks[look.tone];
  return (
    <span className={cx("inline-flex items-center gap-1.5 whitespace-nowrap", color)}>
      <Icon aria-hidden size={16} />
      {look.label}
    </span>
  );
}

function useDownload(customerId: string) {
  const client = createClient(InvoiceService, useTransport());
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();
  async function download(invoiceId: string) {
    setBusy(invoiceId);
    setError(undefined);
    try {
      const { paper } = await client.readPaper({ customerId, invoiceId, format: PaperFormat.PDF });
      if (paper) saveFile(paper.name, paper.type, paper.content);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }
  return { busy, error, download };
}
