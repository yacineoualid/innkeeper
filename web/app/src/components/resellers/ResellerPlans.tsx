// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Plan, PlanService, type ResellerPlan, ResellerService } from "@innkeeper/api";
import { Button, Card, Checkbox, Field, Notice, SelectField } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { describePlan } from "../../lib/plans.ts";
import { describeResellerPlan } from "../../lib/resellers.ts";

const GiB = 1024 ** 3;

/** How much resellers may have, for the staff (ADR-0068, decision 9). */
export function ResellerPlans({ canManage }: { canManage: boolean }) {
  const { data, error, isPending, refetch } = useQuery(ResellerService.method.listResellerPlans);
  const hosts = useQuery(PlanService.method.listPlans, {}).data?.plans;
  const plans = data?.plans ?? [];
  // A new form after each plan that was made.
  const [made, setMade] = useState(0);
  return (
    <>
      <Card
        title="Plans for resellers"
        description="How many customers and projects a reseller may have, how much disk space these have together, and how large one project can be."
      >
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && plans.length === 0 && <p className="text-fg-muted">There are none yet.</p>}
        {plans.length > 0 && (
          <ul aria-label="Plans for resellers" className="divide-y divide-line">
            {plans.map((p) => (
              <PlanItem
                key={p.id}
                plan={p}
                hosts={hosts ?? []}
                canManage={canManage}
                onChange={refetch}
              />
            ))}
          </ul>
        )}
      </Card>
      {canManage && data && hosts && (
        <Card title="New plan for resellers">
          {hosts.length === 0 ? (
            <p className="text-sm text-fg-muted">
              It says how large one project can be, with one of your{" "}
              <Link to="/console/plans" className="font-medium underline">
                plans
              </Link>
              . Make these first.
            </p>
          ) : (
            <PlanForm
              key={made}
              hosts={hosts}
              onDone={async () => {
                await refetch();
                setMade((n) => n + 1);
              }}
            />
          )}
        </Card>
      )}
    </>
  );
}

function PlanItem({
  plan,
  hosts,
  canManage,
  onChange,
}: {
  plan: ResellerPlan;
  hosts: Plan[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const client = createClient(ResellerService, useTransport());
  const [mode, setMode] = useState<"view" | "edit" | "remove">("view");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  async function remove() {
    setBusy(true);
    setError(undefined);
    try {
      await client.removeResellerPlan({ id: plan.id });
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
          <p className="text-sm">{describeResellerPlan(plan)}</p>
          <p className="text-xs text-fg-muted">
            {plan.resellers === 1 ? "1 reseller" : `${plan.resellers} resellers`}
          </p>
        </div>
        {canManage && mode === "view" && (
          <div className="flex flex-wrap gap-2">
            <Button onClick={() => setMode("edit")} aria-label={`Change ${plan.name}`}>
              Change
            </Button>
            {plan.resellers === 0 && (
              <Button onClick={() => setMode("remove")} aria-label={`Remove ${plan.name}`}>
                Remove
              </Button>
            )}
          </div>
        )}
      </div>
      {mode === "edit" && (
        <div className="rounded-md border border-line p-3">
          <PlanForm
            plan={plan}
            hosts={hosts}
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
          <p>Remove the plan {plan.name}? No reseller has it.</p>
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

/** A whole number from a field; undefined for an empty one, and null for what is none. */
function whole(text: string): number | undefined | null {
  if (text.trim() === "") return undefined;
  const n = Number(text);
  return Number.isInteger(n) && n >= 1 && n <= 100_000 ? n : null;
}

/** A form that makes a plan for resellers, or changes one. */
function PlanForm({
  plan,
  hosts,
  onDone,
  onCancel,
}: {
  /** The plan to change; undefined for a new one. */
  plan?: ResellerPlan;
  hosts: Plan[];
  onDone: () => Promise<unknown>;
  onCancel?: () => void;
}) {
  const client = createClient(ResellerService, useTransport());
  const [name, setName] = useState(plan?.name ?? "");
  const [description, setDescription] = useState(plan?.description ?? "");
  const text = (n: number | undefined) => (n === undefined ? "" : String(n));
  const [customers, setCustomers] = useState(plan ? text(plan.customers) : "25");
  const [projects, setProjects] = useState(plan ? text(plan.projects) : "50");
  const [disk, setDisk] = useState(
    plan ? (plan.diskBytes === undefined ? "" : String(Number(plan.diskBytes) / GiB)) : "250",
  );
  const [promiseMore, setPromiseMore] = useState(plan?.promiseMore ?? false);
  const [ownBrand, setOwnBrand] = useState(plan?.ownBrand ?? false);
  const [sells, setSells] = useState(plan?.sells ?? false);
  const [largest, setLargest] = useState(plan?.largestPlanId ?? hosts.at(-1)?.id ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const largestPlan = hosts.find((h) => h.id === largest);
  const smaller = plan && plan.resellers > 0 && largest !== plan.largestPlanId;

  async function save(event: FormEvent) {
    event.preventDefault();
    const most = { customers: whole(customers), projects: whole(projects) };
    const gib = disk.trim() === "" ? undefined : Number(disk);
    const { customers: c, projects: p } = most;
    if (c === null || p === null) {
      const what = c === null ? "Customers" : "Projects";
      setError(`${what} must be a whole number from 1 to 100,000, or empty for no limit.`);
      return;
    }
    if (gib !== undefined && !(gib >= 0.25 && gib <= 1024 * 1024)) {
      setError("Disk space must be a number from 0.25 to 1,048,576, or empty for no limit.");
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      await client.saveResellerPlan({
        plan: {
          id: plan?.id ?? "",
          name,
          description,
          customers: c,
          projects: p,
          diskBytes: gib === undefined ? undefined : BigInt(Math.round(gib * GiB)),
          promiseMore: promiseMore && gib !== undefined,
          largestPlanId: largest,
          ownBrand,
          sells: ownBrand && sells,
        },
      });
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
      aria-label={plan ? `Change ${plan.name}` : "New plan for resellers"}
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
          hint="Resellers who have the plan can read it."
          maxLength={200}
          autoComplete="off"
          value={description}
          onChange={(e) => setDescription(e.target.value)}
        />
      </div>
      <div className="grid gap-3 sm:grid-cols-3">
        <Field
          label="Customers"
          hint="Empty for no limit."
          type="number"
          inputMode="numeric"
          min={1}
          max={100_000}
          value={customers}
          onChange={(e) => setCustomers(e.target.value)}
        />
        <Field
          label="Projects"
          hint="Of all these customers together. Empty for no limit."
          type="number"
          inputMode="numeric"
          min={1}
          max={100_000}
          value={projects}
          onChange={(e) => setProjects(e.target.value)}
        />
        <Field
          label="Disk space (GiB)"
          hint="Of all these projects together. Empty for no limit."
          type="number"
          inputMode="decimal"
          step="any"
          min={0.25}
          max={1024 * 1024}
          value={disk}
          onChange={(e) => setDisk(e.target.value)}
        />
      </div>
      <SelectField
        label="The largest project that they can make"
        hint={
          largestPlan &&
          `${describePlan(largestPlan)}. No plan and no project of theirs has more, of anything.`
        }
        value={largest}
        onChange={(e) => setLargest(e.target.value)}
      >
        {hosts.map((h) => (
          <option key={h.id} value={h.id}>
            {h.name}
          </option>
        ))}
      </SelectField>
      <div className="flex flex-col gap-2">
        {disk.trim() !== "" && (
          <Checkbox
            label="They may promise more disk space than that"
            hint="As most customers use less than their plans say. Once all of it is used, nothing new can be made or made larger. No site stops for it."
            checked={promiseMore}
            onChange={(e) => setPromiseMore(e.target.checked)}
          />
        )}
        <Checkbox
          label="They may have a name of their own"
          hint="Their customers know the panel by it, and not by yours."
          checked={ownBrand}
          onChange={(e) => setOwnBrand(e.target.checked)}
        />
        {ownBrand && (
          <Checkbox
            label="They may sell to their customers here"
            hint="As a firm of their own, with a shop, bills and books at that name. The money goes to them, and you see nothing of it."
            checked={sells}
            onChange={(e) => setSells(e.target.checked)}
          />
        )}
      </div>
      {plan?.sells && plan.resellers > 0 && !(ownBrand && sells) && (
        <Notice tone="warning">
          Whoever sells here now closes their shop with it, and can sell nothing new. What they sold
          goes on, with its bills.
        </Notice>
      )}
      {smaller && (
        <Notice tone="warning">
          {plan.resellers === 1 ? "One reseller has" : `${plan.resellers} resellers have`} this
          plan. All projects of their customers get no more than {largestPlan?.name} from now on.
          What is there already stays.
        </Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" busy={busy}>
          {plan ? "Save plan" : "Create plan"}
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
