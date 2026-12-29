// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Customer, ResellerService, ResellerStopKind } from "@innkeeper/api";
import { Button, Card, Notice, SelectField } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { describeResellerPlan, useReseller } from "../../lib/resellers.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import { StepUpCancelled } from "../../lib/stepup.ts";
import { useStepUp } from "../StepUp.tsx";
import { Given, GivingMeans, useGive } from "./GiveCustomers.tsx";
import { Numbers } from "./Numbers.tsx";
import { StopReseller, Stops } from "./StopReseller.tsx";

/**
 * On a customer's page for the staff: who looks after them, or whom they look after (ADR-0068).
 * Where the installation has no resellers, and nobody is one, there is no word of it.
 */
export function CustomerReseller({
  customer,
  all,
  canManage,
  onChange,
}: {
  customer: Customer;
  all: Customer[];
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const offered = useInstallation().data?.features.includes(Feature.Resellers) ?? false;
  if (customer.reseller) {
    return <IsReseller customer={customer} canManage={canManage} onChange={onChange} />;
  }
  const by = all.find((c) => c.id === customer.resellerId);
  if (by) {
    return <HasReseller customer={customer} by={by} canManage={canManage} onChange={onChange} />;
  }
  if (!offered || !canManage) return null;
  return (
    <CanBeOne customer={customer} resellers={all.filter((c) => c.reseller)} onChange={onChange} />
  );
}

/** A customer whom a reseller looks after. */
function HasReseller({
  customer,
  by,
  canManage,
  onChange,
}: {
  customer: Customer;
  by: Customer;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const [asking, setAsking] = useState(false);
  const [ends, setEnds] = useState(false);
  const { give, busy, error, given } = useGive(onChange);
  const firm = useReseller(by.id).data?.reseller?.firm;
  return (
    <Card
      title="Reseller"
      description={`${by.name} looks after ${customer.name}: they give them plans, and sell to them. You see and can do everything here, too${firm ? ", but not what they sell" : ""}.`}
    >
      <div className="flex flex-col gap-3">
        <p>
          <Link
            to="/console/customers/$customerId"
            params={{ customerId: by.id }}
            className="font-medium underline underline-offset-4"
          >
            Go to {by.name}
          </Link>
        </p>
        {canManage &&
          (asking ? (
            <div className="flex flex-col gap-3">
              <GivingMeans fromReseller={by.name} ends={ends} onEnds={firm ? setEnds : undefined} />
              <div className="flex flex-wrap gap-2">
                <Button
                  variant="primary"
                  busy={busy}
                  onClick={() => void give([customer.id], "", ends).then(() => setAsking(false))}
                >
                  Take {customer.name} over
                </Button>
                <Button onClick={() => setAsking(false)} disabled={busy}>
                  Cancel
                </Button>
              </div>
            </div>
          ) : (
            <div>
              <Button onClick={() => setAsking(true)}>Take them over…</Button>
            </div>
          ))}
        {error && <Notice tone="danger">{error}</Notice>}
        <Given given={given} />
      </div>
    </Card>
  );
}

/** A customer of the host's, who can become a reseller, or go to one. */
function CanBeOne({
  customer,
  resellers,
  onChange,
}: {
  customer: Customer;
  resellers: Customer[];
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const { data } = useQuery(ResellerService.method.listResellerPlans);
  const plans = data?.plans ?? [];
  const [planId, setPlanId] = useState("");
  const plan = plans.find((p) => p.id === planId) ?? plans[0];
  const [to, setTo] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const giving = useGive(onChange);

  async function make(event: FormEvent) {
    event.preventDefault();
    if (!plan) return;
    setBusy(true);
    setError(undefined);
    try {
      const client = createClient(ResellerService, transport);
      await stepUp(() => client.makeReseller({ customerId: customer.id, planId: plan.id }));
      await onChange();
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <Card
      title="Reseller"
      description="A reseller has customers of their own here, and looks after them. You decide how many, and how much they have together."
    >
      <div className="flex flex-col gap-5">
        {data && plans.length === 0 ? (
          <p className="text-sm text-fg-muted">
            To make {customer.name} a reseller,{" "}
            <Link to="/console/resellers" className="font-medium underline">
              make a plan for resellers
            </Link>{" "}
            first.
          </p>
        ) : (
          plan && (
            <form onSubmit={make} aria-label="Make them a reseller" className="flex flex-col gap-3">
              <SelectField
                label="Plan for resellers"
                hint={describeResellerPlan(plan)}
                value={plan.id}
                onChange={(e) => setPlanId(e.target.value)}
              >
                {plans.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </SelectField>
              {error && <Notice tone="danger">{error}</Notice>}
              <div>
                <Button type="submit" busy={busy}>
                  Make {customer.name} a reseller
                </Button>
              </div>
            </form>
          )
        )}
        {resellers.length > 0 && (
          <form
            aria-label="Give them to a reseller"
            className="flex flex-col gap-3 border-t border-line pt-4"
            onSubmit={(e) => {
              e.preventDefault();
              void giving.give([customer.id], to);
            }}
          >
            <SelectField
              label="Or a reseller looks after them from now on"
              value={to}
              onChange={(e) => setTo(e.target.value)}
            >
              <option value="">Choose one</option>
              {resellers.map((r) => (
                <option key={r.id} value={r.id}>
                  {r.name}
                </option>
              ))}
            </SelectField>
            {to !== "" && <GivingMeans />}
            {giving.error && <Notice tone="danger">{giving.error}</Notice>}
            <Given given={giving.given} />
            <div>
              <Button type="submit" busy={giving.busy} disabled={to === ""}>
                Give {customer.name} to them
              </Button>
            </div>
          </form>
        )}
      </div>
    </Card>
  );
}

/** A reseller: what they have of what they may have, and the end of it. */
function IsReseller({
  customer,
  canManage,
  onChange,
}: {
  customer: Customer;
  canManage: boolean;
  onChange: () => Promise<unknown>;
}) {
  const transport = useTransport();
  const stepUp = useStepUp();
  const may = useReseller(customer.id);
  const { data } = useQuery(ResellerService.method.listResellerPlans);
  const plans = data?.plans ?? [];
  const now = may.data?.reseller?.plan;
  const sold = may.data?.reseller?.sold ?? false;
  const firm = may.data?.reseller?.firm;
  // Their product has ended, and they still have customers.
  const ended = may.data?.reseller?.stops.some((s) => s.kind === ResellerStopKind.ENDED) ?? false;
  const [planId, setPlanId] = useState("");
  const next = plans.find((p) => p.id === planId);
  const [ending, setEnding] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const client = createClient(ResellerService, transport);

  async function run(call: () => Promise<unknown>) {
    setBusy(true);
    setError(undefined);
    try {
      await call();
      await Promise.all([may.refetch(), onChange()]);
      setPlanId("");
      setEnding(false);
    } catch (e) {
      if (!(e instanceof StepUpCancelled)) setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card
      title="Reseller"
      description={`${customer.name} looks after customers of their own here. What is on this page besides is their own.`}
    >
      <div className="flex flex-col gap-4">
        {may.error && <Notice tone="danger">{errorMessage(may.error)}</Notice>}
        {may.data?.reseller && <Numbers reseller={may.data.reseller} />}
        <p className="text-sm">
          {now ? (
            <>
              Plan {now.name}: <span className="text-fg-muted">{describeResellerPlan(now)}</span>
            </>
          ) : (
            may.data && "They have no plan yet, and can add nothing until they do."
          )}
        </p>
        {firm && (
          <p className="text-sm">
            They sell to their customers here{firm.name && `, as ${firm.name}`}, and{" "}
            {firm.shopOpen ? "their shop is open" : "their shop is closed"}.{" "}
            <span className="text-fg-muted">You see nothing else of what they sell.</span>
          </p>
        )}
        {sold && (
          <p className="text-sm text-fg-muted">
            They are a reseller by a product. Another plan and the end are changes of that, under
            What they have.
          </p>
        )}
        {canManage && !sold && (ended || plans.some((p) => p.id !== now?.id)) && (
          <form
            aria-label="Another plan for this reseller"
            className="flex flex-col gap-3"
            onSubmit={(e) => {
              e.preventDefault();
              if (next)
                void run(() => client.setResellerPlan({ id: customer.id, planId: next.id }));
            }}
          >
            <SelectField
              label="Another plan"
              hint={next && describeResellerPlan(next)}
              value={planId}
              onChange={(e) => setPlanId(e.target.value)}
            >
              <option value="">Leave it</option>
              {plans
                .filter((p) => ended || p.id !== now?.id)
                .map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
            </SelectField>
            {next && ended && (
              <p className="text-sm">
                Then they are a reseller without a product, and can change everything again.
              </p>
            )}
            {next && (
              <p className="text-sm text-fg-muted">
                What they have already stays, also if it is more. If the largest project is smaller,
                all of theirs get no more than that at once.
                {firm &&
                  !next.sells &&
                  " They could sell nothing new here, and their shop would close. What they sold goes on."}
              </p>
            )}
            <div>
              <Button type="submit" busy={busy && !ending} disabled={!next}>
                Give them this plan
              </Button>
            </div>
          </form>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
        {may.data?.reseller &&
          (canManage ? (
            <div className="border-t border-line pt-4">
              <StopReseller
                reseller={may.data.reseller}
                onChange={() => Promise.all([may.refetch(), onChange()])}
              />
            </div>
          ) : (
            <Stops reseller={may.data.reseller} staff />
          ))}
        {canManage && !sold && (
          <div className="flex flex-col gap-3 border-t border-line pt-4">
            {customer.customers > 0 ? (
              <p className="text-sm text-fg-muted">
                They are a reseller as long as they have customers. To end it, give these to
                somebody else first, in the list of customers.
              </p>
            ) : ending ? (
              <>
                <p>
                  {customer.name} stays your customer, and cannot have customers any more. Their
                  plans for these go.
                  {firm && " Their books stay, and their owners can still read them."}
                </p>
                <div className="flex flex-wrap gap-2">
                  <Button
                    variant="danger"
                    busy={busy}
                    onClick={() =>
                      void run(() => stepUp(() => client.endReseller({ id: customer.id })))
                    }
                  >
                    End it for {customer.name}
                  </Button>
                  <Button onClick={() => setEnding(false)} disabled={busy}>
                    Cancel
                  </Button>
                </div>
              </>
            ) : (
              <div>
                <Button onClick={() => setEnding(true)}>No longer a reseller…</Button>
              </div>
            )}
          </div>
        )}
      </div>
    </Card>
  );
}
