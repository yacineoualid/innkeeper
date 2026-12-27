// SPDX-License-Identifier: AGPL-3.0-only

import { type InvoiceDetails, InvoiceKind, InvoiceState } from "@innkeeper/api";
import { buttonClasses, Card, Notice } from "@innkeeper/ui";
import { formatDate } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import { CopyField } from "../panel/CopyField.tsx";
import { PayCodePicture } from "./PayCodePicture.tsx";

/** How a customer pays a bill: by card and in other ways, or with a transfer. */
export function HowToPay({ details: d }: { details: InvoiceDetails }) {
  const i = d.invoice;
  const bank = d.parties?.seller?.bank;
  const open = i?.state === InvoiceState.OPEN || i?.state === InvoiceState.OVERDUE;
  if (!i || !open || i.kind !== InvoiceKind.INVOICE) return null;
  if (i.movingSince) {
    return (
      <Notice tone="info" title="Your payment is on its way">
        Since {formatDate(i.movingSince)}. It can take some days, and you need not do anything.
      </Notice>
    );
  }
  if (!d.payUrl && !bank?.number) return null;
  return (
    <Card title="How to pay">
      <div className="flex flex-col gap-4">
        {d.payUrl && (
          <div>
            {/* A page of its own, with rules of its own for the browser (ADR-0049). */}
            <a href={d.payUrl} className={buttonClasses({ variant: "primary" })}>
              Pay {i.owed && moneyText(i.owed)} by card or in another way
            </a>
          </div>
        )}
        {bank?.number && <Transfer details={d} or={d.payUrl !== ""} />}
      </div>
    </Card>
  );
}

/** What a customer enters at their bank to pay a bill. */
function Transfer({ details: d, or }: { details: InvoiceDetails; or: boolean }) {
  const i = d.invoice;
  const seller = d.parties?.seller;
  const bank = seller?.bank;
  if (!i || !bank) return null;
  return (
    <>
      <p className="text-sm">
        {or ? "Or transfer " : "Transfer "}
        <strong>{i.owed && moneyText(i.owed)}</strong>
        {i.dueOn && ` by ${formatDate(i.dueOn)}`} to {bank.holder || seller?.name}
        {bank.bankName && `, ${bank.bankName}`}. With the reference, your host finds it at once.
      </p>
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <CopyField label="Account" caption="Account" value={bank.number} />
        {bank.bankCode && (
          <CopyField label="Bank code or BIC" caption="Bank code or BIC" value={bank.bankCode} />
        )}
        <CopyField label="Reference" caption="Reference" value={i.reference} />
      </div>
      {d.payCode && (
        <div className="flex flex-col gap-2">
          <p className="text-sm">Or scan this with your banking app:</p>
          <PayCodePicture code={d.payCode} />
        </div>
      )}
    </>
  );
}
