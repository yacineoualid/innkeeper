// SPDX-License-Identifier: AGPL-3.0-only

import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Customer, CustomerService } from "@innkeeper/api";
import { Button, Card, Notice } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { formatDate } from "../../../lib/format.ts";

/** Says whether the host knows a customer. */
function useKnown(customer: Customer, onChange: () => Promise<unknown>) {
  const transport = useTransport();
  const [busy, setBusy] = useState<"known" | "new">();
  const [error, setError] = useState<string>();
  const set = async (known: boolean) => {
    setBusy(known ? "known" : "new");
    setError(undefined);
    try {
      await createClient(CustomerService, transport).setCustomerKnown({ id: customer.id, known });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  };
  return { set, busy, error };
}

/** Somebody who came through the shop, for their first 30 days (ADR-0052). */
export function Newcomer({
  customer,
  until,
  canManage,
  onChange,
}: {
  customer: Customer;
  until: Timestamp;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const { set, busy, error } = useKnown(customer, onChange);
  return (
    <Card
      title="New customer"
      description={`Until ${formatDate(until)}, or until you say that you know them.`}
    >
      <div className="flex flex-col gap-3">
        <p>
          Meanwhile, all mailboxes and programs of a project together can write to 100 recipients an
          hour, Innkeeper looks for harmful files every hour, and you hear of it if something keeps
          the processor busy. If you suspend a project of theirs, they stay new for 30 days more.
        </p>
        {canManage && (
          <div className="flex flex-wrap gap-2">
            <Button onClick={() => set(true)} busy={busy === "known"} disabled={busy !== undefined}>
              We know them
            </Button>
            <Button
              onClick={() => set(false)}
              busy={busy === "new"}
              disabled={busy !== undefined}
              variant="ghost"
            >
              30 days from today
            </Button>
          </div>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
    </Card>
  );
}

/** Treats a customer as new, with whom something was wrong. */
export function LookCloser({
  customer,
  onChange,
}: {
  customer: Customer;
  onChange: () => Promise<unknown>;
}) {
  const { set, busy, error } = useKnown(customer, onChange);
  return (
    <div className="flex flex-col items-start gap-3">
      <p>
        You know {customer.name}. If you have doubts, treat them as new for 30 days: they send less
        mail, and Innkeeper looks at their files every hour.
      </p>
      <Button onClick={() => set(false)} busy={busy !== undefined}>
        Treat as new
      </Button>
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}
