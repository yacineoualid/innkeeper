// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Account, HostingService, PlanService, Profile, SetupService } from "@innkeeper/api";
import { Button, Notice } from "@innkeeper/ui";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { describeLimits } from "../../lib/hosting.ts";
import { starterPlans } from "../../lib/plans.ts";
import { ProjectLimits } from "../hosting/ProjectLimits.tsx";

/**
 * Turns a personal server into a shared one, and back while there are no
 * customers (ADR-0035, decision 20).
 */
export function LetCustomersIn({ profile, canManage }: { profile: Profile; canManage: boolean }) {
  if (profile === Profile.PERSONAL_SERVER) return canManage ? <LetIn /> : null;
  if (profile !== Profile.PERSONAL_SHARED) return null;
  return (
    <>
      <WholeServer canManage={canManage} />
      {canManage && <GoBack />}
    </>
  );
}

/** Has something done, and all that is shown read again. */
function useChange() {
  const queries = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function run(what: () => Promise<unknown>) {
    setBusy(true);
    setError(undefined);
    try {
      await what();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      await queries.invalidateQueries();
      setBusy(false);
    }
  }
  return { busy, error, run };
}

function LetIn() {
  const transport = useTransport();
  const { busy, error, run } = useChange();
  const [asked, setAsked] = useState(false);
  const letIn = () =>
    run(async () => {
      const plans = createClient(PlanService, transport);
      // Those that are there from the last time stay as they are.
      const there = (await plans.listPlans({})).plans.map((p) => p.name);
      for (const { name, description, limits } of starterPlans) {
        if (!there.includes(name)) await plans.createPlan({ name, description, limits });
      }
      await createClient(SetupService, transport).letCustomersIn({ letIn: true });
    });
  if (!asked) {
    return (
      <div>
        <Button onClick={() => setAsked(true)}>Let customers in…</Button>
      </div>
    );
  }
  return (
    <Notice tone="info" title="Let customers in">
      <div className="flex flex-col gap-3">
        <p>
          The console gets <strong>Customers</strong> and <strong>Plans</strong>, with the plans{" "}
          {starterPlans.map((p) => p.name).join(", ")} to begin with. New projects get a plan, and
          no longer the whole server.
        </p>
        <p>
          Nothing is turned off, and your projects stay as they are. Those that may use the whole
          server are listed here afterwards, so that you can give them limits. You can go back while
          there are no customers.
        </p>
        <div className="flex flex-wrap gap-2">
          <Button variant="primary" busy={busy} onClick={() => void letIn()}>
            Let customers in
          </Button>
          <Button onClick={() => setAsked(false)} disabled={busy}>
            Cancel
          </Button>
        </div>
        {error && <p className="font-medium text-danger-fg">{error}</p>}
      </div>
    </Notice>
  );
}

/** Projects from the time as a personal server, which may take it from all others. */
function WholeServer({ canManage }: { canManage: boolean }) {
  const { data, refetch } = useQuery(HostingService.method.listAccounts);
  const [changing, setChanging] = useState<string>();
  const memory = new Map(data?.servers.map((s) => [s.id, s.memoryBytes]));
  const whole = (a: Account) => {
    const all = memory.get(a.nodeId) ?? 0n;
    return !a.planId && all > 0n && (a.limits?.memoryBytes ?? 0n) >= all;
  };
  const projects = data?.accounts.filter(whole) ?? [];
  if (projects.length === 0) return null;
  return (
    <Notice
      tone="warning"
      title={
        projects.length === 1
          ? "One project may use the whole server"
          : `${projects.length} projects may use the whole server`
      }
    >
      <div className="flex flex-col gap-3">
        <p>
          Beside customers, that can make their projects slow.{" "}
          {canManage && "Give each a plan, or limits of its own."}
        </p>
        <ul aria-label="Projects that may use the whole server" className="flex flex-col gap-3">
          {projects.map((p) => (
            <li key={p.id} className="flex flex-col gap-2">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <span>
                  <strong>{p.name}</strong> · {describeLimits(p.limits)}
                </span>
                {canManage && changing !== p.id && (
                  <Button
                    aria-label={`Limits of ${p.name}`}
                    onClick={() => setChanging(p.id)}
                    disabled={changing !== undefined}
                  >
                    Limits…
                  </Button>
                )}
              </div>
              {changing === p.id && (
                <div className="rounded-md bg-surface text-fg">
                  <ProjectLimits
                    account={p}
                    hasPlans
                    onDone={() => setChanging(undefined)}
                    onChange={refetch}
                  />
                </div>
              )}
            </li>
          ))}
        </ul>
      </div>
    </Notice>
  );
}

function GoBack() {
  const transport = useTransport();
  const { busy, error, run } = useChange();
  const [asked, setAsked] = useState(false);
  if (!asked) {
    return (
      <div className="flex flex-col items-start gap-3">
        <p>
          Add customers in{" "}
          <Link to="/console/customers" className="font-medium underline">
            Customers
          </Link>
          , and say what projects may have in{" "}
          <Link to="/console/plans" className="font-medium underline">
            Plans
          </Link>
          .
        </p>
        <Button onClick={() => setAsked(true)}>Back to a personal server…</Button>
      </div>
    );
  }
  return (
    <Notice tone="info" title="Back to a personal server">
      <div className="flex flex-col gap-3">
        <p>
          This is possible while there are no customers. Customers and plans are out of sight then.
          Projects that have a plan keep what it says, as limits of their own.
        </p>
        <div className="flex flex-wrap gap-2">
          <Button
            variant="primary"
            busy={busy}
            onClick={() =>
              void run(() => createClient(SetupService, transport).letCustomersIn({ letIn: false }))
            }
          >
            Go back
          </Button>
          <Button onClick={() => setAsked(false)} disabled={busy}>
            Cancel
          </Button>
        </div>
        {error && <p className="font-medium text-danger-fg">{error}</p>}
      </div>
    </Notice>
  );
}
