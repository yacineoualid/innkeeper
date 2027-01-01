// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { JobList } from "../../components/jobs/JobList.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/jobs")({ component: JobsPage });

function JobsPage() {
  const me = useCurrentUser().data;
  return can(me, Permission.JobsRead) ? (
    <JobList canManage={can(me, Permission.JobsManage)} />
  ) : (
    <Notice tone="warning">Your role does not include jobs.</Notice>
  );
}
