// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Plan, PlanService } from "@innkeeper/api";
import { SelectField } from "@innkeeper/ui";
import { useState } from "react";
import { describePlan } from "../../lib/plans.ts";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";

/** Whether this installation has plans: a personal server has none (ADR-0035). */
export const useHasPlans = () =>
  useInstallation().data?.features.includes(Feature.Customers) ?? false;

/**
 * The plan for a new project: the smallest one until somebody chooses, or the one that was chosen
 * before; "" is none.
 */
export function usePlanChoice(before?: string) {
  const me = useCurrentUser().data;
  const enabled = useHasPlans() && can(me, Permission.PlansRead);
  const { data } = useQuery(PlanService.method.listPlans, {}, { enabled });
  const plans = data?.plans ?? [];
  const [chosen, choose] = useState(before);
  const planId = chosen ?? plans[0]?.id ?? "";
  return { plans, plan: plans.find((p) => p.id === planId), choose };
}

/** A list to choose a project's plan from; nothing where there are no plans. */
export function PlanChoice({
  plans,
  plan,
  choose,
  without,
}: {
  plans: Plan[];
  plan: Plan | undefined;
  choose: (id: string) => void;
  /** What a project without a plan has. */
  without: string;
}) {
  if (plans.length === 0) return null;
  return (
    <SelectField
      label="Plan"
      hint={plan ? describePlan(plan) : without}
      value={plan?.id ?? ""}
      onChange={(e) => choose(e.target.value)}
    >
      {plans.map((p) => (
        <option key={p.id} value={p.id}>
          {p.name}
        </option>
      ))}
      <option value="">Limits of its own</option>
    </SelectField>
  );
}
