// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Account, DatabaseService } from "@innkeeper/api";
import { Card, PageHead } from "@innkeeper/ui";
import { formatTime } from "../../lib/format.ts";
import { describeDisk, describeFiles, isDiskLimitIdle } from "../../lib/hosting.ts";
import { formatBytes } from "../../lib/nodes.ts";
import { isStaff, useCurrentUser } from "../../lib/session.ts";
import { ProjectNumbers } from "../monitor/ProjectNumbers.tsx";
import { RemoveOwnProject } from "./OwnProjects.tsx";
import { SectionLink } from "./ProjectNav.tsx";
import { ProjectPlan } from "./ProjectPlan.tsx";

/** What a project may use, what it does, and where it is. */
export function PlanAndUse({ project }: { project: Account }) {
  return (
    <>
      <PageHead
        title="Plan and use"
        back={
          <SectionLink projectId={project.id} section="overview">
            Home
          </SectionLink>
        }
      />
      <ProjectPlan project={project} />
      <ProjectNumbers projectId={project.id} limits={project.limits} />
      <Resources project={project} />
      <RemoveOwnProject project={project} />
    </>
  );
}

/** What the project's databases take, which its limit does not count. Its server knows, if it answers. */
function DatabasesSize({ projectId }: { projectId: string }) {
  const { data } = useQuery(
    DatabaseService.method.readDatabaseSizes,
    { projectId },
    { retry: false, refetchOnWindowFocus: false, staleTime: 5 * 60_000 },
  );
  if (!data || data.sizes.length === 0) return null;
  return (
    <>
      <dt className="text-fg-muted">Databases</dt>
      <dd>
        {formatBytes(data.sizes.reduce((sum, s) => sum + s.bytes, 0n))}, not counted in the disk
        space
      </dd>
    </>
  );
}

function Resources({ project }: { project: Account }) {
  const staff = isStaff(useCurrentUser().data);
  const limits = project.limits;
  const files = describeFiles(project);
  return (
    <Card title="Resources">
      <dl className="grid gap-x-6 gap-y-3 text-sm sm:grid-cols-[max-content_1fr]">
        {staff && (
          <>
            <dt className="text-fg-muted">Server</dt>
            <dd>{project.nodeName || "Not placed yet"}</dd>
          </>
        )}
        <dt className="text-fg-muted">User on the server</dt>
        <dd>
          {project.name} (UID {project.uid})
        </dd>
        <dt className="text-fg-muted">Home</dt>
        <dd className="break-all font-mono text-xs leading-5">{project.home}</dd>
        {limits && (
          <>
            <dt className="text-fg-muted">Disk space</dt>
            <dd>
              {describeDisk(project)}
              {files && `, and ${files}`}
              {isDiskLimitIdle(project) &&
                `. It does not hold yet, as disk limits are off on ${project.nodeName || "the server"}.`}
            </dd>
          </>
        )}
        <DatabasesSize projectId={project.id} />
        <dt className="text-fg-muted">Created</dt>
        <dd>{formatTime(project.createdAt)}</dd>
      </dl>
    </Card>
  );
}
