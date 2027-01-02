// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { InvoiceService, InvoiceState } from "@innkeeper/api";
import { Badge, Card, Columns, Notice, PageHead } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { owedText, paperName, stateOf } from "../../../lib/billing.ts";
import { errorMessage } from "../../../lib/errors.ts";
import { lookOf } from "../../../lib/ownBills.ts";
import { onTop } from "../../../lib/taxes.ts";
import { HowToPay } from "../HowToPay.tsx";
import { PaperOf } from "../host/PaperOf.tsx";
import { InvoiceTable } from "../InvoiceTable.tsx";
import { PaperButtons } from "../PaperButtons.tsx";

/** One bill or credit note of a customer's own: how it is paid, what is on it, and its paper. */
export function OwnBill({ customerId, invoiceId }: { customerId: string; invoiceId: string }) {
  const { data, error, isPending } = useQuery(InvoiceService.method.readInvoice, {
    customerId,
    invoiceId,
  });
  const d = data?.details;
  const i = d?.invoice;
  const state = i && stateOf(i);
  // The word that the list has for it. By when it is to be paid stands below.
  const word = i && i.state !== InvoiceState.OPEN ? lookOf(i)?.label : undefined;
  return (
    <div className="flex flex-col gap-6">
      <PageHead
        title={i ? paperName(i) : "Bill"}
        back={<Link to="/panel/bills">Bills</Link>}
        status={state && <Badge tone={state.tone}>{word ?? state.label}</Badge>}
      >
        {i && `${owedText(i)}.`}
      </PageHead>
      {error && <Notice tone="warning">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {d && i && (
        <Columns
          beside={
            <>
              {i.number && (
                <Card title="The paper of it">
                  <PaperButtons
                    customerId={customerId}
                    invoiceId={i.id}
                    data={!d.taxes.some((t) => onTop(t.tax))}
                  />
                </Card>
              )}
              {d.creditNotes.length > 0 && (
                <Card title="Credit notes for it">
                  <InvoiceTable invoices={d.creditNotes} label="Credit notes" area="panel" />
                </Card>
              )}
            </>
          }
        >
          <HowToPay details={d} customerId={customerId} />
          <PaperOf details={d} />
        </Columns>
      )}
    </div>
  );
}
