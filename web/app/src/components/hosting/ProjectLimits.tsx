// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Account,
  type Limit,
  LimitKind,
  type Plan,
  PlanService,
  type ProjectLimits as Read,
} from "@innkeeper/api";
import { Button, Notice, SelectField } from "@innkeeper/ui";
import { X } from "lucide-react";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import {
  describeLimit,
  describePlan,
  limitInfo,
  limitKinds,
  limitName,
  type PlanDraft,
  planDraft,
  planLimits,
  shareKinds,
  withoutExtras,
} from "../../lib/plans.ts";
import { useReseller } from "../../lib/resellers.ts";
import { useSide } from "../../lib/side.tsx";
import { LimitField, PlanFields } from "../plans/PlanFields.tsx";

/** A form that gives a project a plan with exceptions, or limits of its own. */
export function ProjectLimits({
  account,
  hasPlans,
  onDone,
  onChange,
}: {
  account: Account;
  /** A personal server has no plans, and limits only its projects' share. */
  hasPlans: boolean;
  onDone: () => void;
  onChange: () => Promise<unknown>;
}) {
  // Those of whoever looks after its customer, who may be a reseller.
  const side = useSide();
  const resellerId = side.resellerId || account.resellerId;
  const plans = useQuery(PlanService.method.listPlans, { resellerId }, { enabled: hasPlans });
  const may = useReseller(resellerId);
  // As it is now, and not as it was when somebody looked last.
  const limits = useQuery(
    PlanService.method.readProjectLimits,
    { projectId: account.id },
    { gcTime: 0, refetchOnWindowFocus: false },
  );
  const error = plans.error ?? limits.error ?? may.error;
  return (
    <div className="rounded-md border border-line p-3">
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {(plans.data || !hasPlans) && limits.data?.limits && (resellerId === "" || may.data) ? (
        <Editor
          account={account}
          plans={hasPlans ? (plans.data?.plans ?? []) : undefined}
          ceiling={may.data?.largest ?? []}
          now={limits.data.limits}
          onDone={onDone}
          onChange={onChange}
        />
      ) : (
        !error && <p className="text-fg-muted">Loading…</p>
      )}
    </div>
  );
}

function Editor({
  account,
  plans,
  ceiling,
  now,
  onDone,
  onChange,
}: {
  account: Account;
  /** Undefined where there are none. */
  plans: Plan[] | undefined;
  /** The largest project that a reseller can make; empty for the host's customers. */
  ceiling: Limit[];
  now: Read;
  onDone: () => void;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [planId, setPlanId] = useState(now.planId);
  // Without a plan, all that the project may have; with one, its exceptions.
  const [before] = useState<{ all: PlanDraft; exceptions: PlanDraft }>(() => {
    const limits = withoutExtras(now.limits);
    return {
      all: planDraft(limits),
      exceptions: now.planId ? planDraft(limits.filter((l) => l.own)) : {},
    };
  });
  const [all, setAll] = useState(before.all);
  const [exceptions, setExceptions] = useState(before.exceptions);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const plan = plans?.find((p) => p.id === planId);
  const diskSpace = plan
    ? (exceptions[LimitKind.DISK_SPACE] ?? planDraft(plan.limits)[LimitKind.DISK_SPACE])
    : all[LimitKind.DISK_SPACE];

  async function save(event: FormEvent) {
    event.preventDefault();
    if (planId === now.planId && all === before.all && exceptions === before.exceptions) {
      onDone();
      return;
    }
    const parsed = planLimits(plan ? exceptions : all);
    if ("error" in parsed) {
      setError(parsed.error);
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      await createClient(PlanService, transport).setProjectLimits({
        projectId: account.id,
        planId,
        limits: parsed.limits,
      });
      await onChange();
      onDone();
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
      aria-label={`Limits of ${account.name}`}
      className="flex flex-col gap-4"
    >
      {plans && (
        <SelectField
          label="Plan"
          hint={plan ? describePlan(plan) : "What this project may have is said below."}
          value={planId}
          onChange={(e) => setPlanId(e.target.value)}
        >
          {plans.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
          <option value="">Limits of its own</option>
        </SelectField>
      )}
      {plan ? (
        <Exceptions plan={plan} ceiling={ceiling} draft={exceptions} onChange={setExceptions} />
      ) : (
        <PlanFields
          legend={plans ? `What ${account.name} may have` : `New limits for ${account.name}`}
          kinds={plans ? limitKinds : shareKinds}
          ceiling={ceiling}
          draft={all}
          onChange={setAll}
        />
      )}
      {!account.diskLimited && diskSpace && (
        <p className="text-xs text-fg-muted">
          Disk limits are off on the server. This one is kept, and holds once they are turned on, on
          the server’s page.
        </p>
      )}
      <p className="text-xs text-fg-muted">
        What the project has already stays, also if it is more. {account.nodeName || "Its server"}{" "}
        applies the new limits as soon as it gets them.
      </p>
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          Save limits
        </Button>
        <Button onClick={onDone} disabled={busy}>
          Cancel
        </Button>
      </div>
    </form>
  );
}

/** What is different for this one project than its plan says. */
function Exceptions({
  plan,
  ceiling,
  draft,
  onChange,
}: {
  plan: Plan;
  ceiling: Limit[];
  draft: PlanDraft;
  onChange: (draft: PlanDraft) => void;
}) {
  const chosen = limitKinds.filter((k) => draft[k.kind] !== undefined);
  const others = limitKinds.filter((k) => draft[k.kind] === undefined);
  const saysOf = (kind: number) => plan.limits.find((l) => l.kind === kind) ?? { kind };
  return (
    <fieldset className="flex flex-col gap-3">
      <legend className="mb-2 text-sm font-medium">Exceptions from the plan</legend>
      {chosen.length === 0 && (
        <p className="text-sm text-fg-muted">None: the project has what the plan says.</p>
      )}
      {chosen.map((info) => (
        <div key={info.kind} className="flex flex-wrap items-start gap-3">
          <div className="min-w-48 flex-1">
            <LimitField
              info={info}
              plan={describeLimit(saysOf(info.kind))}
              ceiling={ceiling.find((l) => l.kind === info.kind)}
              value={draft[info.kind] ?? ""}
              onChange={(value) => onChange({ ...draft, [info.kind]: value })}
            />
          </div>
          <Button
            className="mt-7"
            aria-label={`As the plan says: ${limitName(info)}`}
            onClick={() => onChange({ ...draft, [info.kind]: undefined })}
          >
            <X aria-hidden size={14} />
            As the plan
          </Button>
        </div>
      ))}
      {others.length > 0 && (
        <div className="max-w-sm">
          <SelectField
            label="Add an exception"
            value=""
            onChange={(e) => {
              const info = limitInfo(Number(e.target.value));
              if (info) onChange({ ...draft, ...planDraft([saysOf(info.kind)]) });
            }}
          >
            <option value="">Choose what is different</option>
            {others.map((info) => (
              <option key={info.kind} value={info.kind}>
                {limitName(info)}
              </option>
            ))}
          </SelectField>
        </div>
      )}
    </fieldset>
  );
}
