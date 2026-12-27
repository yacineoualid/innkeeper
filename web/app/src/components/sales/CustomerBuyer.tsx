// SPDX-License-Identifier: AGPL-3.0-only

import type { Customer } from "@innkeeper/api";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import { BuyerCard } from "./BuyerCard.tsx";

/** A customer's billing details, for those of the staff who may read what is paid. */
export function CustomerBuyer({ customer }: { customer: Customer }) {
  const sells = useInstallation().data?.features.includes(Feature.Commerce) ?? false;
  const me = useCurrentUser().data;
  if (!sells || !can(me, Permission.BillingRead)) return null;
  return (
    <BuyerCard
      customerId={customer.id}
      title="Billing details"
      canManage={can(me, Permission.BillingManage)}
      staff={{ canAccept: can(me, Permission.SalesManage) }}
    />
  );
}
