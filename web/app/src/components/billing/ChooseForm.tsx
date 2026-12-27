// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { CustomerService, InvoiceService, InvoiceState } from "@innkeeper/api";
import { Button, SelectField } from "@innkeeper/ui";
import { useState } from "react";
import { moneyText } from "../../lib/money.ts";

/** Whose a payment is, and for which bill. */
export interface Choice {
  customerId: string;
  customerName: string;
  invoiceId: string;
  invoiceNumber: string;
}

/** Chooses whose a payment is, and for which bill. */
export function ChooseForm({
  onDone,
  onCancel,
}: {
  onDone: (choice: Choice) => void;
  onCancel: () => void;
}) {
  const customers = useQuery(CustomerService.method.listCustomers).data?.customers ?? [];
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
      className="flex flex-col gap-3 rounded-md border border-line p-3"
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
