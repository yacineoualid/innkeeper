// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { CustomerService, InvoiceService, InvoiceState } from "@innkeeper/api";
import { Button, SelectField } from "@innkeeper/ui";
import { useState } from "react";
import { moneyText } from "../../lib/money.ts";
import { useSide } from "../../lib/side.tsx";

/** Whose a payment is, and for which bill. */
export interface Choice {
  customerId: string;
  customerName: string;
  invoiceId: string;
  invoiceNumber: string;
}

/** Chooses whose a payment is, and for which bill. */
export function ChooseForm({
  bare = false,
  onDone,
  onCancel,
}: {
  /** It is alone in a window, and needs no frame. */
  bare?: boolean;
  onDone: (choice: Choice) => void;
  onCancel: () => void;
}) {
  const theirs = useQuery(CustomerService.method.listCustomers).data?.customers ?? [];
  // A reseller may wait for money of somebody whom they do not look after any more.
  const { staff } = useSide();
  const all = { enabled: !staff };
  const due = useQuery(InvoiceService.method.listAllInvoices, { state: InvoiceState.OPEN }, all);
  const late = useQuery(
    InvoiceService.method.listAllInvoices,
    { state: InvoiceState.OVERDUE },
    all,
  );
  const customers = [...theirs.map(({ id, name }) => ({ id, name }))];
  for (const i of [...(due.data?.invoices ?? []), ...(late.data?.invoices ?? [])]) {
    if (i.customerId !== "" && !customers.some((c) => c.id === i.customerId))
      customers.push({ id: i.customerId, name: i.customerName });
  }
  const [customerId, setCustomerId] = useState("");
  const [invoiceId, setInvoiceId] = useState("");
  const bills = useQuery(
    InvoiceService.method.listInvoices,
    { customerId },
    { enabled: customerId !== "" },
  );
  const open =
    bills.data?.invoices.filter(
      (i) => i.state === InvoiceState.OPEN || i.state === InvoiceState.OVERDUE,
    ) ?? [];
  return (
    <form
      aria-label="Whose is it"
      noValidate
      className={
        bare ? "flex flex-col gap-4" : "flex flex-col gap-3 rounded-md border border-line p-3"
      }
      onSubmit={(e) => {
        e.preventDefault();
        const customer = customers.find((c) => c.id === customerId);
        if (!customer) return;
        onDone({
          customerId,
          customerName: customer.name,
          invoiceId,
          invoiceNumber: open.find((i) => i.id === invoiceId)?.number ?? "",
        });
      }}
    >
      <div className="grid grid-cols-1 items-start gap-3 sm:grid-cols-2">
        <SelectField
          label="Customer"
          value={customerId}
          onChange={(e) => {
            setCustomerId(e.target.value);
            setInvoiceId("");
          }}
        >
          <option value="" disabled>
            Choose…
          </option>
          {customers.map((c) => (
            <option key={c.id} value={c.id}>
              {c.name}
            </option>
          ))}
        </SelectField>
        <SelectField
          label="Bill"
          disabled={!customerId}
          value={invoiceId}
          onChange={(e) => setInvoiceId(e.target.value)}
        >
          <option value="">Those that are due first</option>
          {open.map((i) => (
            <option key={i.id} value={i.id}>
              {i.number}
              {i.owed && `, ${moneyText(i.owed)}`}
            </option>
          ))}
        </SelectField>
      </div>
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" disabled={!customerId}>
          It is theirs
        </Button>
        <Button onClick={onCancel}>Cancel</Button>
      </div>
    </form>
  );
}
