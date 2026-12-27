// SPDX-License-Identifier: AGPL-3.0-only

import { useMutation } from "@connectrpc/connect-query";
import { GatewayService, type LostPayment } from "@innkeeper/api";
import { Button, Card, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import { ChooseForm } from "./ChooseForm.tsx";

/** Payments whose bills are gone, since Innkeeper was put back from a backup (ADR-0049). */
export function LostPayments({
  payments,
  canManage,
}: {
  payments: LostPayment[];
  canManage: boolean;
}) {
  return (
    <Card
      title="Payments for bills that are gone"
      description="Innkeeper was put back from a backup, and these bills were written after it was made. Write each bill again, and then say whose payment it is."
    >
      <ul aria-label="Payments for bills that are gone" className="divide-y divide-line text-sm">
        {payments.map((p) => (
          <Lost key={p.paymentId} payment={p} canManage={canManage} />
        ))}
      </ul>
    </Card>
  );
}

function Lost({ payment: p, canManage }: { payment: LostPayment; canManage: boolean }) {
  const queries = useQueryClient();
  const [doing, setDoing] = useState<"choose" | "nobody">();
  const place = useMutation(GatewayService.method.placeLostPayment, {
    onSuccess: () => queries.invalidateQueries(),
  });
  const what = p.amount ? moneyText(p.amount) : "";
  return (
    <li className="flex flex-col gap-2 py-3">
      <div className="flex flex-wrap items-baseline justify-between gap-x-4">
        <span>
          <strong>{p.invoiceNumber}</strong>
          {p.customerName && ` of ${p.customerName}`}
        </span>
        <span className="font-medium tabular-nums">{what}</span>
      </div>
      <p className="text-fg-muted">
        Paid on {formatTime(p.paidAt)} ·{" "}
        <span className="font-mono text-xs break-all">{p.paymentId}</span>
      </p>
      {place.error && <Notice tone="danger">{errorMessage(place.error)}</Notice>}
      {canManage && !doing && (
        <div className="flex flex-wrap gap-2">
          <Button
            aria-label={`Say whose the ${what} are`}
            busy={place.isPending}
            onClick={() => setDoing("choose")}
          >
            Whose is it…
          </Button>
          <Button
            aria-label={`Take the ${what} off the list`}
            disabled={place.isPending}
            onClick={() => setDoing("nobody")}
          >
            Take it off the list…
          </Button>
        </div>
      )}
      {doing === "choose" && (
        <ChooseForm
          onDone={(c) => {
            setDoing(undefined);
            place.mutate({
              paymentId: p.paymentId,
              customerId: c.customerId,
              invoiceId: c.invoiceId,
            });
          }}
          onCancel={() => setDoing(undefined)}
        />
      )}
      {doing === "nobody" && (
        <Notice tone="warning" title="Take it off the list?">
          <div className="flex flex-col gap-3">
            <p>
              Then it is no customer's payment here, and your books have it as not from Innkeeper.
              Do so if you gave the money back at Stripe.
            </p>
            <div className="flex flex-wrap gap-2">
              <Button
                variant="danger"
                onClick={() => {
                  setDoing(undefined);
                  place.mutate({ paymentId: p.paymentId });
                }}
              >
                Take it off the list
              </Button>
              <Button onClick={() => setDoing(undefined)}>Cancel</Button>
            </div>
          </div>
        </Notice>
      )}
    </li>
  );
}
