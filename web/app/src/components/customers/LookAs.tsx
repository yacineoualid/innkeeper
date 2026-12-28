// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Customer, CustomerService, type Look } from "@innkeeper/api";
import { Button, Card, Field, Notice } from "@innkeeper/ui";
import { Eye } from "lucide-react";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { enterLook } from "../../lib/look.ts";

/** Lets a member of the staff see the panel as a customer does, for a reason that the customer can read. */
export function LookAs({
  customer,
  onEnter = (look, id) => enterLook(look, id),
}: {
  customer: Customer;
  onEnter?: (look: Look, customerId: string) => void;
}) {
  const transport = useTransport();
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function begin(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      const customers = createClient(CustomerService, transport);
      const { look } = await customers.beginLook({ customerId: customer.id, reason });
      if (look) onEnter(look, customer.id);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card title="Look as this customer">
      <form onSubmit={begin} className="flex flex-col gap-3">
        <p className="text-sm text-fg-muted">
          You see the panel as {customer.name} does, in this tab, for an hour at most. You can
          change nothing meanwhile, and see no files, secrets and terminals.
        </p>
        <div className="grid gap-3 sm:grid-cols-[1fr_auto] sm:items-end">
          <Field
            label="Why do you look? The customer can read this."
            placeholder="You asked why your site is slow"
            required
            minLength={3}
            maxLength={200}
            autoComplete="off"
            value={reason}
            onChange={(e) => setReason(e.target.value)}
          />
          <Button type="submit" busy={busy}>
            {!busy && <Eye aria-hidden size={14} />}
            Look
          </Button>
        </div>
        {error && <Notice tone="danger">{error}</Notice>}
      </form>
    </Card>
  );
}
