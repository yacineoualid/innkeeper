// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Limit, type Plan, PlanService } from "@innkeeper/api";
import { Button, Card, EmptyState, Notice } from "@innkeeper/ui";
import { Layers, Plus } from "lucide-react";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { describePlan, starterPlans } from "../../lib/plans.ts";
import { useReseller, within } from "../../lib/resellers.ts";
import { useSide } from "../../lib/side.tsx";
import { PlanEditor } from "./PlanEditor.tsx";

/** The plans, and for managers forms to make and change them (ADR-0035). */
export function PlanList({ canManage }: { canManage: boolean }) {
  const { resellerId } = useSide();
  const list = useQuery(PlanService.method.listPlans, { resellerId });
  const { data, refetch } = list;
  // A reseller's plans stay below what their host lets one project have.
  const may = useReseller(resellerId);
  const ceiling = may.data?.largest ?? [];
  const known = data !== undefined && (resellerId === "" || may.data !== undefined);
  const error = list.error ?? may.error;
  const plans = data?.plans ?? [];
  // A new form after each plan that was made.
  const [made, setMade] = useState(0);
  return (
    <>
      <Card title="Plans">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {!known && !error && <p className="text-fg-muted">Loading…</p>}
        {known &&
          (plans.length === 0 ? (
            <EmptyState
              icon={<Layers size={28} />}
              title="No plans yet"
              action={
                canManage && (
                  <StartWithThree resellerId={resellerId} ceiling={ceiling} onDone={refetch} />
                )
              }
            >
              A plan says what a project may have and use.{" "}
              {resellerId === ""
                ? "Projects without one have limits of their own."
                : "Each project that you make has one."}
            </EmptyState>
          ) : (
            <ul aria-label="Plans" className="divide-y divide-line">
              {plans.map((p) => (
                <PlanItem
                  key={p.id}
                  plan={p}
                  ceiling={ceiling}
                  canManage={canManage}
                  onChange={refetch}
                />
              ))}
            </ul>
          ))}
      </Card>
      {canManage && known && (
        <Card title="New plan">
          <PlanEditor
            key={made}
            resellerId={resellerId}
            ceiling={ceiling}
            onDone={async () => {
              await refetch();
              setMade((n) => n + 1);
            }}
          />
        </Card>
      )}
    </>
  );
}

/** Makes the three plans that Innkeeper offers, as far as a reseller may have them. */
function StartWithThree({
  resellerId,
  ceiling,
  onDone,
}: {
  resellerId: string;
  ceiling: Limit[];
  onDone: () => Promise<unknown>;
}) {
  const client = createClient(PlanService, useTransport());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function start() {
    setBusy(true);
    setError(undefined);
    try {
      for (const { name, description, limits } of starterPlans) {
        await client.createPlan({
          name,
          description,
          limits: within(limits, ceiling),
          resellerId,
        });
      }
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      await onDone();
      setBusy(false);
    }
  }
  return (
    <div className="flex flex-col items-center gap-3">
      <Button variant="primary" busy={busy} onClick={() => void start()}>
        {!busy && <Plus aria-hidden size={14} />}
        Start with {starterPlans.map((p) => p.name).join(", ")}
      </Button>
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

function PlanItem({
  plan,
  ceiling,
  canManage,
  onChange,
}: {
  plan: Plan;
  ceiling: Limit[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(PlanService, useTransport());
  const [mode, setMode] = useState<"view" | "edit" | "remove">("view");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function remove() {
    setBusy(true);
    setError(undefined);
    try {
      await client.removePlan({ id: plan.id });
      await onChange();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <li className="flex flex-col gap-3 py-3">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <p className="font-medium break-words">{plan.name}</p>
          {plan.description && (
            <p className="text-sm break-words text-fg-muted">{plan.description}</p>
          )}
          <p className="text-sm">{describePlan(plan)}</p>
          <p className="text-xs text-fg-muted">
            {plan.projects === 1 ? "1 project" : `${plan.projects} projects`}
          </p>
        </div>
        {canManage && mode === "view" && (
          <div className="flex flex-wrap gap-2">
            <Button onClick={() => setMode("edit")} aria-label={`Change ${plan.name}`}>
              Change
            </Button>
            {plan.projects === 0 && (
              <Button onClick={() => setMode("remove")} aria-label={`Remove ${plan.name}`}>
                Remove
              </Button>
            )}
          </div>
        )}
      </div>
      {mode === "edit" && (
        <div className="rounded-md border border-line p-3">
          <PlanEditor
            plan={plan}
            ceiling={ceiling}
            onDone={async () => {
              await onChange();
              setMode("view");
            }}
            onCancel={() => setMode("view")}
          />
        </div>
      )}
      {mode === "remove" && (
        <div className="flex flex-col gap-3 rounded-md border border-line p-3">
          <p>Remove the plan {plan.name}? No project has it.</p>
          {error && <Notice tone="danger">{error}</Notice>}
          <div className="flex flex-wrap gap-2">
            <Button variant="danger" busy={busy} onClick={() => void remove()}>
              Remove {plan.name}
            </Button>
            <Button onClick={() => setMode("view")} disabled={busy}>
              Cancel
            </Button>
          </div>
        </div>
      )}
    </li>
  );
}
