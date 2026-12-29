// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { HostingService, PlanService } from "@innkeeper/api";
import { Card, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { errorMessage } from "../../lib/errors.ts";
import { describePlan } from "../../lib/plans.ts";
import { useReseller } from "../../lib/resellers.ts";
import { Permission } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";
import { Numbers } from "./Numbers.tsx";
import { Stops } from "./StopReseller.tsx";

/** Where a reseller's people start: what they have of what they may have, and what comes next. */
export function ResellerOverview() {
  const { resellerId, name, can } = useSide();
  const may = useReseller(resellerId);
  const plans = useQuery(PlanService.method.listPlans, { resellerId });
  const projects = useQuery(HostingService.method.listAccounts, { resellerId });
  const r = may.data?.reseller;
  const error = may.error ?? plans.error ?? projects.error;
  const stopped = projects.data?.accounts.filter((a) => a.suspension).length ?? 0;
  const link = "font-medium underline underline-offset-4";
  const steps = [
    {
      done: (plans.data?.plans.length ?? 0) > 0,
      may: can(Permission.PlansManage),
      text: (
        <>
          <Link to="/console/plans" className={link}>
            Make a plan
          </Link>
          : what a project of a customer may have.
        </>
      ),
    },
    {
      done: (r?.customers ?? 0) > 0,
      may: can(Permission.CustomersManage),
      text: (
        <>
          <Link to="/console/customers" className={link}>
            Add a customer
          </Link>
          : they get an invitation, and sign in with a passkey.
        </>
      ),
    },
    {
      done: (r?.projects ?? 0) > 0,
      may: can(Permission.ProjectsManage),
      text: "Give them a project on their page, or a place in which they make one themselves.",
    },
  ].filter((s) => s.may && !s.done);
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold break-words">{name}</h1>
        <p className="text-fg-muted">
          Your customers, their projects, and what these may have. What is your own is in the
          Customer panel.
        </p>
      </div>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {!r && !error && <p className="text-fg-muted">Loading…</p>}
      {r && <Stops reseller={r} staff={false} />}
      {r && (
        <div className="grid gap-4 lg:grid-cols-2">
          <Card title="What you have">
            <div className="flex flex-col gap-4">
              {!r.plan && (
                <Notice tone="warning">
                  Your host has not said yet how much you may have. Until then, you can add nothing:
                  ask them.
                </Notice>
              )}
              <Numbers reseller={r} />
              {may.data && may.data.largest.length > 0 && (
                <p className="text-sm">
                  The largest project that you can make:{" "}
                  <span className="text-fg-muted">
                    {describePlan({ limits: may.data.largest })}
                  </span>
                </p>
              )}
              {stopped > 0 && (
                <p className="text-sm">
                  <Link to="/console/accounts" className={link}>
                    {stopped === 1 ? "1 project" : `${stopped} projects`}
                  </Link>{" "}
                  {stopped === 1 ? "is" : "are"} suspended.
                </p>
              )}
            </div>
          </Card>
          {r.plan && steps.length > 0 && plans.data && (
            <Card title="What comes next">
              <ol className="flex list-decimal flex-col gap-2 ps-5">
                {steps.map((s, i) => (
                  // biome-ignore lint/suspicious/noArrayIndexKey: they are always the same, in this order
                  <li key={i}>{s.text}</li>
                ))}
              </ol>
            </Card>
          )}
        </div>
      )}
    </div>
  );
}
