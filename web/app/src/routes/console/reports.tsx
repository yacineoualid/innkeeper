// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute, Link } from "@tanstack/react-router";
import { ReportContacts } from "../../components/reports/ReportContacts.tsx";
import { Reports } from "../../components/reports/Reports.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/reports")({ component: ReportsPage });

function ReportsPage() {
  const me = useCurrentUser().data;
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Abuse reports</h1>
        <p className="text-fg-muted">
          Anybody can report on{" "}
          <Link to="/report" className="underline underline-offset-4">
            a page of its own
          </Link>{" "}
          what is wrong with something that is hosted here, such as a false page of a bank.
        </p>
      </div>
      {can(me, Permission.ProjectsManage) ? (
        <>
          <Reports />
          <ReportContacts canChange={can(me, Permission.SettingsManage)} />
        </>
      ) : (
        <Notice tone="warning">Your role does not include reports.</Notice>
      )}
    </div>
  );
}
