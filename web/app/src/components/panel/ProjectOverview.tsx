// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Account, DatabaseService, type Site, SiteService } from "@innkeeper/api";
import { Badge, buttonClasses, Card, EmptyState, Notice } from "@innkeeper/ui";
import { Globe } from "lucide-react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { describeDisk, describeFiles, isDiskLimitIdle } from "../../lib/hosting.ts";
import { formatBytes } from "../../lib/nodes.ts";
import { isStaff, useCurrentUser } from "../../lib/session.ts";
import { describeSiteState, kindLabel, siteRefreshInterval } from "../../lib/sites.ts";
import { SuspendCard } from "../hosting/Suspend.tsx";
import { ProjectNumbers } from "../monitor/ProjectNumbers.tsx";
import { BringOffer } from "./Bring.tsx";
import { RemoveOwnProject } from "./OwnProjects.tsx";
import { SectionLink } from "./ProjectNav.tsx";
import { ProjectPlan } from "./ProjectPlan.tsx";

/** What a project has, what it uses, and where it is. */
export function ProjectOverview({ project, canManage }: { project: Account; canManage: boolean }) {
  return (
    <>
      <BringOffer project={project} />
      <SitesAtAGlance projectId={project.id} canManage={canManage} />
      <ProjectPlan project={project} />
      <ProjectNumbers projectId={project.id} limits={project.limits} />
      <Resources project={project} />
      <SuspendCard project={project} />
      <RemoveOwnProject project={project} />
    </>
  );
}

function SitesAtAGlance({ projectId, canManage }: { projectId: string; canManage: boolean }) {
  const { data, error, isPending } = useQuery(
    SiteService.method.listSites,
    { projectId },
    { refetchInterval: (query) => siteRefreshInterval(query.state.data?.sites ?? []) },
  );
  const sites = data?.sites ?? [];
  return (
    <Card title="At a glance">
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && sites.length === 0 && (
        <EmptyState
          icon={<Globe size={28} />}
          title="Nothing here yet"
          action={
            canManage && (
              <div className="flex flex-wrap justify-center gap-3">
                <SectionLink
                  projectId={projectId}
                  section="apps"
                  className={buttonClasses({ variant: "primary" })}
                >
                  Install an app
                </SectionLink>
                <SectionLink projectId={projectId} section="sites" className={buttonClasses()}>
                  Make a site
                </SectionLink>
              </div>
            )
          }
        >
          Install an app such as WordPress from the catalogue, or make a site for your own files or
          code.
        </EmptyState>
      )}
      {sites.length > 0 && (
        <ul aria-label="At a glance" className="divide-y divide-line">
          {sites.map((s) => (
            <SiteAtAGlance key={s.id} site={s} projectId={projectId} />
          ))}
        </ul>
      )}
    </Card>
  );
}

function SiteAtAGlance({ site, projectId }: { site: Site; projectId: string }) {
  const { label, tone } = describeSiteState(site);
  const address = site.domains.find((d) => d.primary)?.name || site.previewDomain;
  return (
    <li className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2 text-sm first:pt-0 last:pb-0">
      <SectionLink
        projectId={projectId}
        section="sites"
        className="font-medium underline-offset-4 hover:underline"
      >
        {site.name}
      </SectionLink>
      <Badge tone={tone}>{label}</Badge>
      {site.locked && <Badge tone="warning">Closed to visitors</Badge>}
      <span className="text-fg-muted">{kindLabel(site)}</span>
      {address && !site.locked && (
        <a
          href={`https://${address}/`}
          target="_blank"
          rel="noreferrer"
          className="ms-auto break-all underline underline-offset-4"
        >
          {address}
        </a>
      )}
    </li>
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
