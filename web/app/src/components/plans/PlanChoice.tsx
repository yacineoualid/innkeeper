// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Plan, PlanService } from "@innkeeper/api";
import { SelectField } from "@innkeeper/ui";
import { useState } from "react";
import { describePlan } from "../../lib/plans.ts";
import { Permission } from "../../lib/session.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import { useSide } from "../../lib/side.tsx";

/** Whether this installation has plans: a personal server has none (ADR-0035). */
export const useHasPlans = () =>
  useInstallation().data?.features.includes(Feature.Customers) ?? false;

/**
 * The plan for a new project: the smallest one until somebody chooses, or the one that was chosen
 * before; "" is none. The plans are those of the host, or of a reseller: whoever looks after the
 * customer who gets the project.
 */
export function usePlanChoice(before?: string, resellerId = "") {
  const side = useSide();
  const enabled = useHasPlans() && side.can(Permission.PlansRead);
  const { data } = useQuery(PlanService.method.listPlans, { resellerId }, { enabled });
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
  /** What a project without a plan has; undefined where it needs one. */
  without?: string;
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
      {without && <option value="">Limits of its own</option>}
    </SelectField>
  );
}
