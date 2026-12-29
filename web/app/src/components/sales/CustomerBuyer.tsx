// SPDX-License-Identifier: AGPL-3.0-only

import type { Customer } from "@innkeeper/api";
import { Permission } from "../../lib/session.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import { useSide } from "../../lib/side.tsx";
import { BuyerCard } from "./BuyerCard.tsx";

/** A customer's billing details, for those of the staff who may read what is paid. */
export function CustomerBuyer({ customer }: { customer: Customer }) {
  const sells = useInstallation().data?.features.includes(Feature.Commerce) ?? false;
  const { can } = useSide();
  if (!sells || !can(Permission.BillingRead)) return null;
  return (
    <BuyerCard
      customerId={customer.id}
      title="Billing details"
      canManage={can(Permission.BillingManage)}
      staff={{ canAccept: can(Permission.SalesManage) }}
    />
  );
}
