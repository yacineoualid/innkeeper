// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Account,
  ChangeService,
  type LimitKind,
  ProductKind,
  SubscriptionService,
} from "@innkeeper/api";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../../../lib/errors.ts";
import { isStaff, useCurrentUser } from "../../../lib/session.ts";
import { canChange } from "../../sales/ChangeIt.tsx";

/** The next plan with more room for something, and what it takes to have it. Staff changes a plan elsewhere. */
export function useNextPlan(
  project: Pick<Account, "id" | "customerId"> | undefined,
  kind: LimitKind,
  used: number,
) {
  const staff = isStaff(useCurrentUser().data);
  const queries = useQueryClient();
  const transport = useTransport();
  const customerId = project?.customerId ?? "";
  const theirs = useQuery(
    SubscriptionService.method.listSubscriptions,
    { customerId },
    { enabled: !staff && !!customerId, retry: false },
  );
  const has = theirs.data?.subscriptions.find(
    (s) => s.projectId === project?.id && s.kind === ProductKind.HOSTING && canChange(s),
  );
  const choices = useQuery(
    ChangeService.method.listChoices,
    { customerId, subscriptionId: has?.id ?? "" },
    { enabled: !!has, retry: false },
  );
  // The cheapest with more room, for as long as they pay now.
  const next = choices.data?.choices.find((c) => {
    const l = c.limits.find((x) => x.kind === kind);
    const more = l && (l.most === undefined || Number(l.most) > used);
    return more && c.tooMuch.length === 0 && c.price?.period === has?.price?.period;
  });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function change() {
    setBusy(true);
    setError(undefined);
    try {
      await createClient(ChangeService, transport).changeSubscription({
        customerId,
        subscriptionId: has?.id,
        priceId: next?.price?.id,
      });
      await queries.invalidateQueries();
    } catch (e) {
      setError(errorMessage(e));
    }
    setBusy(false);
  }
  return {
    staff,
    has,
    next,
    loading: theirs.isLoading || choices.isLoading,
    /** Whoever is here may not see what is paid for it. */
    hidden: !!(theirs.error || choices.error),
    change,
    busy,
    error,
  };
}
