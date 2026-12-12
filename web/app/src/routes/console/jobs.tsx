// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { Notice } from "../../components/Form.tsx";
import { JobList } from "../../components/jobs/JobList.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/jobs")({ component: JobsPage });

function JobsPage() {
  const me = useCurrentUser().data;
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Jobs</h1>
        <p className="text-fg-muted">
          Work the control plane does in the background. A failed job is tried again with longer
          waits, up to its last attempt. Finished jobs are kept for a day, failed ones for 30 days.
        </p>
      </div>
      {can(me, Permission.JobsRead) ? (
        <JobList canManage={can(me, Permission.JobsManage)} />
      ) : (
        <Notice tone="warning">Your role does not include jobs.</Notice>
      )}
    </div>
  );
}
