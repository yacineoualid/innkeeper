// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { SubscriptionService } from "@innkeeper/api";
import { Card, Notice } from "@innkeeper/ui";
import { errorMessage } from "../../lib/errors.ts";
import { SubscriptionItem } from "./SubscriptionItem.tsx";

/** What a customer has, for its owners in the panel (ADR-0045, decision 23). */
export function OwnProducts({ customerId, title }: { customerId: string; title: string }) {
  const { data, error, isPending } = useQuery(SubscriptionService.method.listSubscriptions, {
    customerId,
  });
  const now = data?.subscriptions.filter((s) => !s.endedAt) ?? [];
  const ended = data?.subscriptions.filter((s) => s.endedAt) ?? [];
  return (
    <Card title={title}>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && now.length === 0 && <p className="text-fg-muted">Nothing yet.</p>}
      {now.length > 0 && (
        <ul aria-label={title} className="divide-y divide-line">
          {now.map((s) => (
            <SubscriptionItem key={s.id} subscription={s} />
          ))}
        </ul>
      )}
      {ended.length > 0 && (
        <details className="mt-3">
          <summary className="cursor-pointer text-sm font-medium">
            What you had ({ended.length})
          </summary>
          <ul aria-label="What you had" className="divide-y divide-line">
            {ended.map((s) => (
              <SubscriptionItem key={s.id} subscription={s} />
            ))}
          </ul>
        </details>
      )}
    </Card>
  );
}
