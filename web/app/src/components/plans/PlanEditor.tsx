// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { type Excess, type Limit, type Plan, PlanService } from "@innkeeper/api";
import { Button, Field, Notice } from "@innkeeper/ui";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import {
  describeLimit,
  limitInfo,
  limitKinds,
  limitName,
  type PlanDraft,
  planDraft,
  planLimits,
  starterPlans,
} from "../../lib/plans.ts";
import { within } from "../../lib/resellers.ts";
import { PlanFields } from "./PlanFields.tsx";

/**
 * Every kind is in the draft of a plan, so that nothing is left out unseen. A reseller's plan has no
 * more of anything than the largest project that they can make.
 */
const whole = (limits: Limit[], ceiling: Limit[]): PlanDraft => ({
  ...Object.fromEntries(limitKinds.map((k) => [k.kind, k.choice ? "yes" : ""])),
  ...planDraft(within(limits, ceiling)),
});

/** A form that makes a plan, or changes one. */
export function PlanEditor({
  plan,
  resellerId = "",
  ceiling = [],
  onDone,
  onCancel,
}: {
  /** The plan to change; undefined for a new one. */
  plan?: Plan;
  /** Whose plan it is to be; empty for the host's. */
  resellerId?: string;
  /** The largest project that this reseller can make. */
  ceiling?: Limit[];
  onDone: () => Promise<unknown>;
  onCancel?: () => void;
}) {
  const client = createClient(PlanService, useTransport());
  const [name, setName] = useState(plan?.name ?? "");
  const [description, setDescription] = useState(plan?.description ?? "");
  const [draft, setDraft] = useState(() =>
    whole(plan?.limits ?? starterPlans[0]?.limits ?? [], ceiling),
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  /** What projects have more of than the plan would allow, once that was asked. */
  const [excesses, setExcesses] = useState<Excess[]>();

  async function save(event: FormEvent) {
    event.preventDefault();
    const parsed = planLimits(draft);
    if ("error" in parsed) {
      setError(parsed.error);
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      if (!plan) {
        await client.createPlan({ name, description, limits: parsed.limits, resellerId });
      } else {
        if (plan.projects > 0 && !excesses) {
          const over = (await client.previewPlan({ id: plan.id, limits: parsed.limits })).excesses;
          if (over.length > 0) {
            setExcesses(over);
            return;
          }
        }
        await client.updatePlan({ id: plan.id, name, description, limits: parsed.limits });
      }
      await onDone();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form
      onSubmit={save}
      noValidate
      aria-label={plan ? `Change ${plan.name}` : "New plan"}
      className="flex flex-col gap-4"
    >
      <div className="grid gap-3 sm:grid-cols-2">
        <Field
          label="Name"
          required
          maxLength={60}
          autoComplete="off"
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
        <Field
          label="Description"
          hint="Customers who have the plan can read it."
          maxLength={200}
          autoComplete="off"
          value={description}
          onChange={(e) => setDescription(e.target.value)}
        />
      </div>
      <PlanFields
        legend="What a project with this plan may have"
        ceiling={ceiling}
        draft={draft}
        onChange={(d) => {
          setDraft(d);
          setExcesses(undefined);
        }}
      />
      {plan && plan.projects > 0 && (
        <p className="text-sm text-fg-muted">
          {plan.projects === 1 ? "One project has" : `${plan.projects} projects have`} this plan. A
          change holds for {plan.projects === 1 ? "it" : "all of them"} at once, except where one
          has an exception.
        </p>
      )}
      {excesses && <Excesses excesses={excesses} />}
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          {!plan ? "Create plan" : excesses ? "Save all the same" : "Save plan"}
        </Button>
        {onCancel && (
          <Button onClick={onCancel} disabled={busy}>
            Cancel
          </Button>
        )}
      </div>
    </form>
  );
}

/** The projects that have more than a plan would allow. */
function Excesses({ excesses }: { excesses: Excess[] }) {
  return (
    <Notice tone="warning">
      <p>
        Some projects have more than that. They keep what they have, and cannot add to it; one that
        is over its disk space cannot write any more.
      </p>
      <ul aria-label="Projects with more" className="mt-2 list-disc ps-5">
        {excesses.map((e) => {
          const info = limitInfo(e.kind);
          return (
            <li key={`${e.projectId} ${e.kind}`}>
              {e.projectName}: {info ? limitName(info) : "Something"},{" "}
              {describeLimit({ kind: e.kind, most: e.used })} of{" "}
              {describeLimit({ kind: e.kind, most: e.most })}
            </li>
          );
        })}
      </ul>
    </Notice>
  );
}
