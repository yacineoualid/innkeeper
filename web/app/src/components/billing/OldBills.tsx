// SPDX-License-Identifier: AGPL-3.0-only

import { Code, ConnectError, createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type OldBill, OldBillState, OldBillsService } from "@innkeeper/api";
import { Badge, Button, Card, Dialog, Notice, SkeletonText, type Tone } from "@innkeeper/ui";
import { keepPreviousData, useQuery as useReactQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { oldAmount, oldDay } from "../../lib/oldBilling.ts";

const states: Record<OldBillState, { label: string; tone: Tone }> = {
  [OldBillState.UNSPECIFIED]: { label: "", tone: "neutral" },
  [OldBillState.PAID]: { label: "Paid", tone: "success" },
  [OldBillState.OPEN]: { label: "Was open", tone: "info" },
  [OldBillState.CANCELLED]: { label: "Cancelled", tone: "neutral" },
  [OldBillState.REFUNDED]: { label: "Paid back", tone: "neutral" },
  [OldBillState.COLLECTED]: { label: "With a collector", tone: "warning" },
  [OldBillState.PENDING]: { label: "Payment on its way", tone: "info" },
};

/**
 * The bills that another program wrote a customer before they came here (ADR-0071, decision 17). They are to be
 * read, and count for nothing. There is nothing of this if there are none.
 */
export function OldBills({ customerId, own }: { customerId: string; own?: boolean }) {
  // How many are left out on each page before this one.
  const [pages, setPages] = useState<number[]>([]);
  const { data, error } = useQuery(
    OldBillsService.method.listOldBills,
    { customerId, skip: pages.at(-1) ?? 0 },
    { placeholderData: keepPreviousData },
  );
  const [open, setOpen] = useState<OldBill>();
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data || (data.bills.length === 0 && pages.length === 0)) return null;
  return (
    <Card
      title="Bills from before"
      description={
        own
          ? "They were written before your account came here. You can read them. What was still open of them is among your bills above."
          : "Another program wrote them, before this customer came here. What was still open of them is among the bills above."
      }
    >
      <div className="flex flex-col gap-3">
        <ul aria-label="Bills from before" className="divide-y divide-line">
          {data.bills.map((b) => (
            <li
              key={String(b.id)}
              className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 py-3"
            >
              <div className="min-w-0">
                <p className="flex flex-wrap items-center gap-2">
                  <button
                    type="button"
                    onClick={() => setOpen(b)}
                    className="font-medium underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
                  >
                    Bill {b.number}
                  </button>
                  {states[b.state].label && (
                    <Badge tone={states[b.state].tone}>{states[b.state].label}</Badge>
                  )}
                </p>
                <p className="text-fg-muted text-sm">
                  {b.issuedOn && oldDay(b.issuedOn)}
                  {b.paidOn && ` · paid on ${oldDay(b.paidOn)}`}
                </p>
              </div>
              <span className="font-medium tabular-nums">{oldAmount(b.total, b.currency)}</span>
            </li>
          ))}
        </ul>
        {(pages.length > 0 || data.next > 0) && (
          <div className="flex flex-wrap gap-3">
            {pages.length > 0 && (
              <Button size="sm" onClick={() => setPages(pages.slice(0, -1))}>
                Newer ones
              </Button>
            )}
            {data.next > 0 && (
              <Button size="sm" onClick={() => setPages([...pages, data.next])}>
                Older ones
              </Button>
            )}
          </div>
        )}
      </div>
      {open && (
        <OneOldBill
          customerId={customerId}
          id={open.id}
          number={open.number}
          area={own ? "panel" : "console"}
          onClose={() => setOpen(undefined)}
        />
      )}
    </Card>
  );
}

/** What stood on one of them. */
function OneOldBill({
  customerId,
  id,
  number,
  area,
  onClose,
}: {
  customerId: string;
  id: bigint;
  /** What stands on it. */
  number: string;
  /** Whose pages the links lead to. */
  area: "console" | "panel";
  onClose: () => void;
}) {
  const { data, error } = useQuery(OldBillsService.method.readOldBill, { customerId, id });
  const b = data?.bill;
  const amount = (text: string) => oldAmount(text, b?.currency ?? "");
  const row = "flex items-baseline justify-between gap-4 py-1.5";
  return (
    <Dialog
      open
      onOpenChange={onClose}
      title={`Bill ${number}`}
      description={[
        b?.issuedOn && `Of ${oldDay(b.issuedOn)}`,
        b?.dueOn && `due on ${oldDay(b.dueOn)}`,
        b?.paidOn && `paid on ${oldDay(b.paidOn)}`,
      ]
        .filter(Boolean)
        .join(", ")}
    >
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {!data && !error && <SkeletonText lines={4} />}
      {data && (
        <div className="flex flex-col gap-4">
          <ul aria-label="What it was for" className="divide-y divide-line">
            {data.lines.map((l, n) => (
              // biome-ignore lint/suspicious/noArrayIndexKey: they never change
              <li key={n} className={row}>
                <span className="min-w-0 whitespace-pre-line break-words">{l.text}</span>
                <span className="shrink-0 tabular-nums">{amount(l.amount)}</span>
              </li>
            ))}
          </ul>
          <dl className="flex flex-col">
            {[
              ["Without tax", data.net],
              ["Tax", data.tax],
              ["Paid with credit", data.credit],
            ].map(
              ([label, text = ""]) =>
                Number(text) !== 0 && (
                  <div key={label} className={row}>
                    <dt className="text-fg-muted">{label}</dt>
                    <dd className="tabular-nums">{amount(text)}</dd>
                  </div>
                ),
            )}
            <div className={`${row} font-medium`}>
              <dt>Sum</dt>
              <dd className="tabular-nums">{amount(b?.total ?? "")}</dd>
            </div>
          </dl>
          {data.invoiceId && (
            <p>
              Something was still open of it.{" "}
              <Link
                to={
                  area === "console"
                    ? "/console/bills/$customerId/$invoiceId"
                    : "/panel/bills/$customerId/$invoiceId"
                }
                params={{ customerId, invoiceId: data.invoiceId }}
                className="font-medium underline"
              >
                {area === "panel" ? "Go to what is to be paid" : "Go to that bill"}
              </Link>
            </p>
          )}
          <p className="text-fg-muted">
            {data.firm && `Written by ${data.firm}. `}This is what the bill said, and no bill
            itself. Whoever needs the paper asks for it.
          </p>
        </div>
      )}
    </Dialog>
  );
}

/**
 * Opens the bill that an old address named, such as /viewinvoice.php?id=90, whichever of somebody's customers has it
 * (ADR-0071, decision 26).
 */
export function AskedBill({
  customerIds,
  id,
  onClose,
}: {
  customerIds: string[];
  /** The other program's own number for it. */
  id: bigint;
  onClose: () => void;
}) {
  const client = createClient(OldBillsService, useTransport());
  const { data, error, isPending } = useReactQuery({
    queryKey: ["the bill that an old address named", String(id), ...customerIds],
    queryFn: async () => {
      for (const customerId of customerIds) {
        const { bill } = await client.readOldBill({ customerId, id }).catch((e: unknown) => {
          if (ConnectError.from(e).code === Code.NotFound) return { bill: undefined };
          throw e;
        });
        if (bill) return { customerId, number: bill.number };
      }
      return null;
    },
    retry: false,
  });
  if (isPending) return null;
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data) {
    return (
      <Notice tone="warning" title="The bill that you have looked for is not here">
        All that we have of yours is below. If one is missing, please ask us.
      </Notice>
    );
  }
  return <OneOldBill {...data} id={id} area="panel" onClose={onClose} />;
}
