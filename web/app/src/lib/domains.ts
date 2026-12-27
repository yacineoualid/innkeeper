// SPDX-License-Identifier: AGPL-3.0-only

import { createQueryOptions, useTransport } from "@connectrpc/connect-query";
import { OwnDomainService } from "@innkeeper/api";
import { useQueries } from "@tanstack/react-query";
import { customersWith, isStaff, Permission, useCurrentUser } from "./session.ts";

/** Whether whoever is signed in, as a customer, has a domain here. */
export function useHasDomains(): boolean {
  const me = useCurrentUser().data;
  const transport = useTransport();
  const customers = me && !isStaff(me) ? customersWith(me, Permission.BillingRead) : [];
  const all = useQueries({
    queries: customers.map((c) =>
      createQueryOptions(
        OwnDomainService.method.listOwnDomains,
        { customerId: c.customerId },
        { transport },
      ),
    ),
  });
  return all.some((q) => (q.data?.domains.length ?? 0) > 0);
}
