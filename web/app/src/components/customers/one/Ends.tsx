// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Customer, CustomerService } from "@innkeeper/api";
import { Button, Field, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { StepUpCancelled } from "../../../lib/stepup.ts";
import { useStepUp } from "../../StepUp.tsx";

/** Another name for a customer. */
export function Rename({
  customer,
  onChange,
}: {
  customer: Customer;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [name, setName] = useState(customer.name);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function save(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      await createClient(CustomerService, transport).renameCustomer({ id: customer.id, name });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form aria-label="Their name" onSubmit={save} className="flex flex-col gap-3">
      <div className="grid gap-3 sm:grid-cols-[1fr_auto] sm:items-end">
        <Field
          label="The customer's name"
          required
          maxLength={100}
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
        <Button type="submit" busy={busy} disabled={name.trim() === customer.name}>
          Save name
        </Button>
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
    </form>
  );
}

/** The end of a customer who has nothing any more. */
export function Remove({ customer }: { customer: Customer }) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const navigate = useNavigate();
  const queries = useQueryClient();
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function remove() {
    setBusy(true);
    setError(undefined);
    try {
      const customers = createClient(CustomerService, transport);
      await stepUp(() => customers.removeCustomer({ id: customer.id }));
      await navigate({ to: "/console/customers" });
      // The list there would still have the customer from before.
      await queries.invalidateQueries();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col gap-3">
      <p className="text-sm text-fg-muted">
        {customer.projects > 0
          ? "It still has projects: remove them, or move them, first."
          : "Its people lose their access. Their accounts stay, as they may be in other customers."}
      </p>
      {error && <Notice tone="danger">{error}</Notice>}
      {customer.projects === 0 && (
        <div className="flex flex-wrap gap-2">
          {asking ? (
            <>
              <Button variant="danger" busy={busy} onClick={() => void remove()}>
                Remove {customer.name}
              </Button>
              <Button onClick={() => setAsking(false)} disabled={busy}>
                Keep
              </Button>
            </>
          ) : (
            <Button onClick={() => setAsking(true)}>Remove customer</Button>
          )}
        </div>
      )}
    </div>
  );
}
