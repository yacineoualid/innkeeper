// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type PriceChange, PriceChangeService } from "@innkeeper/api";
import { Button, Card, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import { priceText } from "../../lib/sales.ts";

interface PartProps {
  canManage: boolean;
  onChange: () => Promise<unknown>;
}

/** What became of other prices for those who have something (ADR-0048, decisions 21 to 24). */
export function PriceChanges({ canManage, onChange }: PartProps) {
  const { data, error } = useQuery(PriceChangeService.method.listPriceChanges);
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data || data.changes.length === 0) return null;
  return (
    <Card
      title="Other prices for those who have it"
      description="You start one under Products, with Earlier prices."
    >
      <ul aria-label="Other prices for those who have it" className="divide-y divide-line text-sm">
        {data.changes.map((c) => (
          <Change key={c.id} change={c} canManage={canManage} onChange={onChange} />
        ))}
      </ul>
    </Card>
  );
}

/** How far it is, such as "2 pay it, 1 agreed, 3 have not answered". */
function howFar(c: PriceChange): string {
  const parts = [
    [c.applied, "pay it"],
    [c.agreed, "agreed and will pay it"],
    [c.told, "were told and will pay it"],
    [c.asked, "have not answered"],
    [c.declined, "said no"],
  ] as const;
  const said = parts.filter(([n]) => n > 0).map(([n, what]) => `${n} ${what}`);
  return said.length > 0 ? said.join(", ") : "Nobody is left";
}

function Change({ change: c, canManage, onChange }: PartProps & { change: PriceChange }) {
  const client = createClient(PriceChangeService, useTransport());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function stop() {
    setBusy(true);
    setError(undefined);
    try {
      await client.stopPriceChange({ id: c.id });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  const open = !c.stopped && c.asked + c.agreed + c.told > 0;
  return (
    <li className="flex flex-wrap items-start gap-x-4 gap-y-2 py-3">
      <div className="flex min-w-0 flex-1 basis-64 flex-col gap-1">
        <p className="font-medium break-words">{c.productName}</p>
        <p>
          {c.from && priceText(c.from)} → {c.to && priceText(c.to)}, from{" "}
          {c.startsOn && formatDate(c.startsOn)} on
        </p>
        <p>
          {c.stopped && "Stopped. "}
          {howFar(c)}.
        </p>
        {c.without.length > 0 && !c.stopped && (
          <details>
            <summary className="cursor-pointer font-medium">
              Who did not agree ({c.without.length})
            </summary>
            <ul className="mt-1 flex flex-col gap-1">
              {c.without.map((w) => (
                <li key={w.subscriptionId}>
                  <Link
                    to="/console/customers/$customerId"
                    params={{ customerId: w.customerId }}
                    className="underline underline-offset-4"
                  >
                    {w.customerName}
                  </Link>{" "}
                  <span className="text-fg-muted">
                    · {w.declined ? "said no" : "has not answered"}
                  </span>
                </li>
              ))}
            </ul>
          </details>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
      </div>
      {canManage && open && (
        <Button busy={busy} aria-label={`Stop it: ${c.productName}`} onClick={() => void stop()}>
          Stop it
        </Button>
      )}
    </li>
  );
}
