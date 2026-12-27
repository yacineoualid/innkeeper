// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { AgainService, SubscriptionService } from "@innkeeper/api";
import { buttonClasses, Card, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { errorMessage } from "../../lib/errors.ts";
import { ChangeIt } from "./ChangeIt.tsx";
import { EndIt } from "./EndIt.tsx";
import { Offer } from "./Offer.tsx";
import { SubscriptionItem } from "./SubscriptionItem.tsx";
import { useRights, Waiting, WithdrawIt } from "./WithdrawIt.tsx";

/** What a customer has, for its owners in the panel (ADR-0045, decision 23). */
export function OwnProducts({
  customerId,
  title,
  canManage = false,
}: {
  customerId: string;
  title: string;
  /** Whether they may end something. */
  canManage?: boolean;
}) {
  const { data, error, isPending } = useQuery(SubscriptionService.method.listSubscriptions, {
    customerId,
  });
  const rights = useRights(customerId, canManage);
  const goods = useQuery(AgainService.method.listGoods, { customerId }, { enabled: canManage });
  const more = goods.data?.shop?.open && goods.data.shop.goods.length > 0;
  const now = data?.subscriptions.filter((s) => !s.endedAt) ?? [];
  const ended = data?.subscriptions.filter((s) => s.endedAt) ?? [];
  return (
    <Card title={title}>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {rights && rights.waiting.length > 0 && (
        <div className="mb-3 flex flex-col gap-3">
          <Waiting customerId={customerId} rights={rights} />
        </div>
      )}
      {data && now.length === 0 && (
        <p className="text-fg-muted">{ended.length > 0 ? "Nothing now." : "Nothing yet."}</p>
      )}
      {now.length > 0 && (
        <ul aria-label={title} className="divide-y divide-line">
          {now.map((s) => (
            <SubscriptionItem key={s.id} subscription={s}>
              {canManage && (
                <>
                  <Offer customerId={customerId} subscription={s} />
                  <div className="flex flex-wrap gap-2">
                    <ChangeIt customerId={customerId} subscription={s} />
                    <EndIt customerId={customerId} subscription={s} />
                    <WithdrawIt customerId={customerId} subscription={s} rights={rights} />
                  </div>
                </>
              )}
            </SubscriptionItem>
          ))}
        </ul>
      )}
      {canManage && (more || goods.data?.domains) && (
        <div className="mt-3 flex flex-wrap gap-3">
          {more && (
            <Link
              to="/panel/order"
              search={{ customer: customerId }}
              className={buttonClasses({ variant: "secondary" })}
            >
              Order something more…
            </Link>
          )}
          {goods.data?.domains && (
            <Link
              to="/panel/order"
              search={{ customer: customerId, what: "domain" }}
              className={buttonClasses({ variant: "secondary" })}
            >
              Order a domain…
            </Link>
          )}
        </div>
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
