// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Customer, CustomerService, type Look } from "@innkeeper/api";
import { Button, Dialog, Field, Notice } from "@innkeeper/ui";
import { Eye } from "lucide-react";
import { type FormEvent, useId, useRef, useState } from "react";
import { useAsked } from "../../lib/asked.ts";
import { errorMessage } from "../../lib/errors.ts";
import { enterLook } from "../../lib/look.ts";

/** Lets a member of the staff see the panel as a customer does, for a reason that the customer can read. */
export function LookIn({
  customer,
  onEnter = (look, id) => enterLook(look, id),
}: {
  customer: Pick<Customer, "id" | "name">;
  onEnter?: (look: Look, customerId: string) => void;
}) {
  const transport = useTransport();
  const id = useId();
  const field = useRef<HTMLInputElement>(null);
  const [open, setOpen] = useState(false);
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  useAsked("look", () => setOpen(true));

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
    <>
      <Button onClick={() => setOpen(true)}>See what they see</Button>
      <Dialog
        open={open}
        onOpenChange={(to) => !busy && setOpen(to)}
        title={`The panel as ${customer.name} sees it`}
        description="In this tab, for an hour at most. You can change nothing meanwhile, and see no files, secrets and terminals."
        initialFocus={field}
        footer={
          <>
            <Button type="submit" form={id} variant="primary" busy={busy}>
              {!busy && <Eye aria-hidden size={16} />}
              Look
            </Button>
            <Button onClick={() => setOpen(false)} disabled={busy}>
              Cancel
            </Button>
          </>
        }
      >
        <form id={id} onSubmit={begin} className="flex flex-col gap-3">
          <Field
            ref={field}
            label="Why do you look? The customer can read this."
            placeholder="You asked why your site is slow"
            required
            minLength={3}
            maxLength={200}
            autoComplete="off"
            value={reason}
            onChange={(e) => setReason(e.target.value)}
          />
          {error && <Notice tone="danger">{error}</Notice>}
        </form>
      </Dialog>
    </>
  );
}
