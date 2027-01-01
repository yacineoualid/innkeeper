// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { CustomerService, type GetMoveResponse, type Move, MoveState } from "@innkeeper/api";
import { Card, Facts, Timeline, textLink } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { comparedWords } from "../../lib/comparisons.ts";
import { itsWay } from "../../lib/moves.ts";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";
import { useHasPlans, usePlanChoice } from "../plans/PlanChoice.tsx";

/** How far an account is on its way here, in five steps or four. */
export function ItsWay({ data }: { data: GetMoveResponse }) {
  const m = data.move as Move;
  return (
    <div className="rounded-xl border border-line bg-surface px-5 py-4">
      <Timeline across label="Its way here" steps={itsWay(m, comparedWords(data))} />
    </div>
  );
}

/** Whose project it is, with what, and what stayed there. */
export function Becomes({ data }: { data: GetMoveResponse }) {
  const m = data.move as Move;
  const me = useCurrentUser().data;
  const plans = useHasPlans();
  const enabled = plans && can(me, Permission.CustomersRead) && !!data.choices?.customerId;
  const customers = useQuery(CustomerService.method.listCustomers, {}, { enabled });
  const { plan } = usePlanChoice(data.choices?.planId ?? "");
  // Before it is chosen, there is a form for it. What a customer brings goes into what they have.
  if (!m.projectId || m.brought || m.state === MoveState.GIVEN_UP) return null;
  const customer = customers.data?.customers.find((c) => c.id === data.choices?.customerId);
  const facts: [string, ReactNode][] = [
    [
      "Project",
      m.projectRemoved ? (
        `${m.projectName}, which was removed`
      ) : (
        <Link
          key="project"
          to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
          params={{ projectId: m.projectId, section: undefined }}
          className={textLink}
        >
          {m.projectName}
        </Link>
      ),
    ],
  ];
  if (plans) {
    facts.push(
      [
        "Customer",
        customer ? (
          <Link
            key="customer"
            to="/console/customers/$customerId"
            params={{ customerId: customer.id }}
            className={textLink}
          >
            {customer.name}
          </Link>
        ) : (
          "Nobody: your own"
        ),
      ],
      ["Plan", plan?.name ?? "The usual limits"],
    );
  }
  facts.push([
    "Left out",
    data.choices && data.choices.leaveOut.length > 0 ? data.choices.leaveOut.join(", ") : "Nothing",
  ]);
  return (
    <Card title="What becomes of it">
      <Facts facts={facts} />
    </Card>
  );
}
