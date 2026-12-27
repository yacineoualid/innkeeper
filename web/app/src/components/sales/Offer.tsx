// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { OfferState, PriceChangeService, type Subscription } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import { moneyText } from "../../lib/money.ts";
import { periods } from "../../lib/sales.ts";
import { onTop, plusTax } from "../../lib/taxes.ts";
import { nameOf } from "./EndIt.tsx";

/** Another price for what a customer has, in a sentence. */
export function OfferLine({ subscription: s }: { subscription: Subscription }) {
  const o = s.offer;
  const amount = o?.pays?.gross ?? o?.amount;
  if (!o?.from || !amount) return null;
  const after = periods.find((p) => p.value === s.price?.period)?.after ?? "";
  const from = `${moneyText(amount)} ${after}${plusTax(onTop(s.tax))} from ${formatDate(o.from)} on`;
  if (o.state === OfferState.ASKED) return <p>Asked for another price: {from}. No answer yet.</p>;
  return (
    <p>
      Another price: {from}
      {o.state === OfferState.AGREED && ", as was agreed"}.
    </p>
  );
}

/** Asks a customer's owner whether they agree to a higher price (ADR-0048, decision 22). */
export function Offer({
  customerId,
  subscription: s,
}: {
  customerId: string;
  subscription: Subscription;
}) {
  const client = createClient(PriceChangeService, useTransport());
  const queries = useQueryClient();
  const [busy, setBusy] = useState<"yes" | "no">();
  const [error, setError] = useState<string>();
  const o = s.offer;
  const amount = o?.pays?.gross ?? o?.amount;
  if (o?.state !== OfferState.ASKED || !o.from || !amount) return null;
  async function answer(agree: boolean) {
    setBusy(agree ? "yes" : "no");
    setError(undefined);
    try {
      await client.answerPriceChange({ customerId, subscriptionId: s.id, agree });
      await queries.invalidateQueries();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(undefined);
    }
  }
  const after = periods.find((p) => p.value === s.price?.period)?.after ?? "";
  return (
    <section
      aria-label={`Another price for ${nameOf(s)}`}
      className="flex flex-col gap-3 rounded-md border border-line p-3 text-sm"
    >
      <p>
        Your host would like to have{" "}
        <strong>
          {moneyText(amount)} {after}
        </strong>
        {plusTax(onTop(s.tax))} for it from {formatDate(o.from)} on. That is only so if you agree.
        Without your yes, the price stays as it is.
      </p>
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button
          variant="primary"
          busy={busy === "yes"}
          disabled={busy !== undefined}
          onClick={() => void answer(true)}
        >
          I agree to {moneyText(amount)}
        </Button>
        <Button
          busy={busy === "no"}
          disabled={busy !== undefined}
          onClick={() => void answer(false)}
        >
          No, keep the price
        </Button>
      </div>
    </section>
  );
}
