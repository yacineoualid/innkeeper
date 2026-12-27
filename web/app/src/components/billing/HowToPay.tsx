// SPDX-License-Identifier: AGPL-3.0-only

import { type InvoiceDetails, InvoiceKind, InvoiceState } from "@innkeeper/api";
import { Card } from "@innkeeper/ui";
import { formatDate } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import { CopyField } from "../panel/CopyField.tsx";
import { PayCodePicture } from "./PayCodePicture.tsx";

/** What a customer enters at their bank to pay a bill. */
export function HowToPay({ details: d }: { details: InvoiceDetails }) {
  const i = d.invoice;
  const seller = d.parties?.seller;
  const bank = seller?.bank;
  const open = i?.state === InvoiceState.OPEN || i?.state === InvoiceState.OVERDUE;
  if (!i || !open || i.kind !== InvoiceKind.INVOICE || !bank?.number) return null;
  return (
    <Card title="How to pay">
      <div className="flex flex-col gap-4">
        <p className="text-sm">
          Transfer <strong>{i.owed && moneyText(i.owed)}</strong>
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
      </div>
    </Card>
  );
}
