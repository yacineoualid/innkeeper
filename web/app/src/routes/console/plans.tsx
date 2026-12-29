// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { PlanList } from "../../components/plans/PlanList.tsx";
import { Permission } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/plans")({ component: PlansPage });

function PlansPage() {
  const { can, staff } = useSide();
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Plans</h1>
        <p className="text-fg-muted">
          A plan says what a project may have and use.{" "}
          {staff
            ? "Give each project one under Hosting accounts; a single project can have exceptions."
            : "Each project of your customers has one, and a single project can have exceptions."}
        </p>
      </div>
      {can(Permission.PlansRead) ? (
        <PlanList canManage={can(Permission.PlansManage)} />
      ) : (
        <Notice tone="warning">Your role does not include plans.</Notice>
      )}
    </div>
  );
}
