// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Customer, type Place, PlaceService, type Plan, PlanService } from "@innkeeper/api";
import { Button, Card, Field, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { describePlan } from "../../lib/plans.ts";
import { useSide } from "../../lib/side.tsx";
import { useHasPlans } from "../plans/PlanChoice.tsx";

/** How many projects of which plan a customer may make itself (ADR-0035). */
export function Places({ customer, canManage }: { customer: Customer; canManage: boolean }) {
  const hasPlans = useHasPlans();
  const side = useSide();
  // The plans of whoever looks after them.
  const { resellerId } = customer;
  const plans = useQuery(PlanService.method.listPlans, { resellerId }, { enabled: hasPlans });
  const places = useQuery(
    PlaceService.method.listPlaces,
    { customerId: customer.id },
    { enabled: hasPlans },
  );
  if (!hasPlans) return null;
  // Those that come with a product are under what they have.
  const given = places.data?.places.filter((p) => !p.subscriptionId) ?? [];
  const error = plans.error ?? places.error;
  return (
    <Card
      title="Places for projects"
      description={`How many projects of each plan the owners of ${customer.name} can make themselves${resellerId === "" ? ", besides those that come with a product" : ""}. A project that goes leaves its place free.`}
    >
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {(plans.isPending || places.isPending) && !error && <p className="text-fg-muted">Loading…</p>}
      {plans.data && places.data && plans.data.plans.length === 0 && (
        <p className="text-sm text-fg-muted">
          {side.resellerId === resellerId ? (
            <>
              There are no plans yet.{" "}
              <Link to="/console/plans" className="font-medium underline">
                Make them
              </Link>{" "}
              first.
            </>
          ) : (
            "The reseller who looks after them has no plans yet."
          )}
        </p>
      )}
      {plans.data && places.data && plans.data.plans.length > 0 && (
        <PlacesForm
          // As they are now, also after somebody else changed them.
          key={given.map((p) => `${p.planId} ${p.places}`).join()}
          customer={customer}
          plans={plans.data.plans}
          places={given}
          canManage={canManage}
          onSaved={places.refetch}
        />
      )}
    </Card>
  );
}

function PlacesForm({
  customer,
  plans,
  places,
  canManage,
  onSaved,
}: {
  customer: Customer;
  plans: Plan[];
  places: Place[];
  canManage: boolean;
  onSaved: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const [counts, setCounts] = useState<Record<string, string>>(() =>
    Object.fromEntries(places.map((p) => [p.planId, String(p.places)])),
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const taken = (plan: Plan) => places.find((p) => p.planId === plan.id)?.taken ?? 0;

  async function save(event: FormEvent) {
    event.preventDefault();
    const wanted = plans.map((p) => ({
      planId: p.id,
      name: p.name,
      places: Number(counts[p.id]?.trim() || "0"),
    }));
    const wrong = wanted.find(
      (w) => !Number.isInteger(w.places) || w.places < 0 || w.places > 10_000,
    );
    if (wrong) {
      setError(`Places for ${wrong.name} must be a whole number from 0 to 10,000.`);
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      await createClient(PlaceService, transport).setPlaces({
        customerId: customer.id,
        places: wanted.map(({ planId, places }) => ({ planId, places })),
      });
      await onSaved();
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
      aria-label="Places for projects"
      className="flex flex-col gap-4"
    >
      <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
        {plans.map((p) => (
          <Field
            key={p.id}
            label={p.name}
            hint={[describePlan(p), taken(p) > 0 && `${taken(p)} taken`]
              .filter(Boolean)
              .join(" · ")}
            type="number"
            inputMode="numeric"
            min={0}
            max={10_000}
            disabled={!canManage}
            value={counts[p.id] ?? "0"}
            onChange={(e) => setCounts({ ...counts, [p.id]: e.target.value })}
          />
        ))}
      </div>
      {error && <Notice tone="danger">{error}</Notice>}
      {canManage && (
        <div>
          <Button type="submit" variant="primary" busy={busy}>
            Save places
          </Button>
        </div>
      )}
    </form>
  );
}
