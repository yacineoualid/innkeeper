// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type InvoiceDetails, type InvoiceLine, InvoiceService } from "@innkeeper/api";
import { Button, Checkbox, Dialog, Field, Notice, TextArea } from "@innkeeper/ui";
import { type FormEvent, useId, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { decimalText, parseAmount } from "../../../lib/money.ts";

/** What a line costs with its tax, roughly: the most that a field for it begins with. */
function grossOf(d: InvoiceDetails, l: InvoiceLine): bigint {
  const net = l.net?.units ?? 0n;
  const rate = BigInt(d.taxes[l.tax - 1]?.tax?.rate ?? 0);
  return (net * (10000n + rate) + 5000n) / 10000n;
}

/** The window that takes a bill back, or a part of it, with a credit note. */
export function TakeBack({
  details: d,
  customerId,
  onDone,
  onClose,
}: {
  details: InvoiceDetails;
  customerId: string;
  onDone: () => Promise<unknown>;
  onClose: () => void;
}) {
  const transport = useTransport();
  const id = useId();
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
    <Dialog
      open
      onOpenChange={(to) => !to && !busy && onClose()}
      title="Take it back"
      description="A credit note with a number of its own takes the bill back. What the customer paid for it is their credit then: it pays their next bill, or you pay it out."
      footer={
        <>
          <Button type="submit" form={id} variant="danger" busy={busy}>
            Write the credit note
          </Button>
          <Button onClick={onClose} disabled={busy}>
            Cancel
          </Button>
        </>
      }
    >
      <form
        id={id}
        onSubmit={save}
        noValidate
        aria-label="Take it back"
        className="flex flex-col gap-4"
      >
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
      </form>
    </Dialog>
  );
}
