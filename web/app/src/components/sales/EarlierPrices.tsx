// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { Period, type Price, type Product, ProductService } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { priceText } from "../../lib/sales.ts";
import { PriceChangeForm } from "./PriceChangeForm.tsx";

/** How many have a product at a price. */
export function Have({ count }: { count: number }) {
  if (count === 0) return null;
  return <span className="text-fg-muted"> · {count === 1 ? "1 has it" : `${count} have it`}</span>;
}

/** The prices that something had before, and another one for those who still have one of them. */
export function EarlierPrices({
  product,
  canManage,
  onClose,
}: {
  product: Pick<Product, "id" | "name" | "prices">;
  canManage: boolean;
  /** Without it, it is alone in a window. */
  onClose?: () => void;
}) {
  const [changes, setChanges] = useState("");
  const [started, setStarted] = useState(false);
  const { data, error, isPending } = useQuery(ProductService.method.listPrices, {
    productId: product.id,
  });
  const ended = (data?.prices ?? []).filter((p: Price) => p.endedAt);
  // What is offered now in its place.
  const now = (old: Price) =>
    product.prices.find(
      (p) => p.period === old.period && p.amount?.currency === old.amount?.currency,
    );
  return (
    <div
      className={
        onClose ? "flex flex-col gap-3 rounded-md border border-line p-3" : "flex flex-col gap-3"
      }
    >
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && ended.length === 0 && (
        <p className="text-sm">{product.name} has had no other prices.</p>
      )}
      {ended.length > 0 && (
        <ul aria-label={`Earlier prices of ${product.name}`} className="text-sm">
          {ended.map((p) => (
            <li key={p.id}>
              {priceText(p)}
              <span className="text-fg-muted">
                {" "}
                · from {formatTime(p.createdAt)} to {formatTime(p.endedAt)}
              </span>
              <Have count={p.subscriptions} />
              {canManage && p.subscriptions > 0 && p.period !== Period.ONCE && now(p) && (
                <div className="py-2">
                  {changes === p.id ? (
                    <PriceChangeForm
                      from={p}
                      to={now(p) as Price}
                      onDone={() => {
                        setChanges("");
                        setStarted(true);
                      }}
                      onCancel={() => setChanges("")}
                    />
                  ) : (
                    <Button
                      aria-label={`Change it for them… ${priceText(p)}`}
                      onClick={() => {
                        setChanges(p.id);
                        setStarted(false);
                      }}
                    >
                      Change it for them…
                    </Button>
                  )}
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
      {started && (
        <Notice tone="success">
          They get an email. What becomes of it is under{" "}
          <Link
            to="/console/sales/{-$section}"
            params={{ section: "renewals" }}
            className="font-medium underline"
          >
            Renewals
          </Link>
          .
        </Notice>
      )}
      {onClose && (
        <div>
          <Button onClick={onClose}>Close</Button>
        </div>
      )}
    </div>
  );
}
