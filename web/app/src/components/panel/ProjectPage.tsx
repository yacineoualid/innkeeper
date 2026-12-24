// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { AccountState, HostingService } from "@innkeeper/api";
import { Badge, Card, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { describeState, formatCpu, refreshInterval, stateDetail } from "../../lib/hosting.ts";
import { formatBytes } from "../../lib/nodes.ts";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";
import { AlertNotices } from "../monitor/Alerts.tsx";
import { ProjectNumbers } from "../monitor/ProjectNumbers.tsx";
import { SiteRequests } from "../monitor/SiteRequests.tsx";
import { Backups } from "./Backups.tsx";
import { CatalogueCard } from "./Catalogue.tsx";
import { ContainerAppsCard } from "./ContainerApps.tsx";
import { Databases } from "./Databases.tsx";
import { FilesCard } from "./Files.tsx";
import { ProcessesCard } from "./Processes.tsx";
import { ReturningProject } from "./ReturningProject.tsx";
import { Sites } from "./Sites.tsx";
import { SshKeys } from "./SshKeys.tsx";
import { TerminalCard } from "./Terminal.tsx";

/** A project: its sites and apps, and what it runs on. */
export function ProjectPage({ id }: { id: string }) {
  const canManage = can(useCurrentUser().data, Permission.HostingManage);
  const { data, error, isPending } = useQuery(
    HostingService.method.listAccounts,
    {},
    { refetchInterval: (query) => refreshInterval(query.state.data?.accounts ?? []) },
  );
  const back = (
    <Link to="/panel" className="text-sm text-fg-muted underline-offset-4 hover:underline">
      All projects
    </Link>
  );
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (isPending) return <p className="text-fg-muted">Loading…</p>;
  const project = data.accounts.find((a) => a.id === id);
  if (!project) {
    return (
      <div className="flex flex-col gap-4">
        {back}
        <Notice tone="warning">This project does not exist, or it was removed.</Notice>
      </div>
    );
  }
  const { label, tone } = describeState(project.state);
  const detail = stateDetail(project);
  const returning =
    project.state === AccountState.RESTORING || project.state === AccountState.DATA_MISSING;
  const limits = project.limits;
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-2">
        {back}
        <div className="flex flex-wrap items-center gap-3">
          <h1 className="text-2xl font-semibold break-all">{project.name}</h1>
          <Badge tone={tone}>{label}</Badge>
        </div>
        {detail && !returning && <p className="text-sm text-fg-muted">{detail}</p>}
        <AlertNotices accountId={project.id} />
        {returning && <ReturningProject projectId={project.id} canManage={canManage} />}
      </div>

      <Sites projectId={project.id} canManage={canManage} />

      <SiteRequests projectId={project.id} canManage={canManage} />

      <CatalogueCard
        projectId={project.id}
        memoryLimit={limits?.memoryBytes ?? 0n}
        canManage={canManage}
      />

      <ProcessesCard projectId={project.id} canManage={canManage} />

      <ContainerAppsCard projectId={project.id} canManage={canManage} />

      <Databases projectId={project.id} projectName={project.name} canManage={canManage} />

      <SshKeys projectId={project.id} canManage={canManage} />

      <FilesCard projectId={project.id} canManage={canManage} />

      <TerminalCard projectId={project.id} canManage={canManage} />

      <Backups projectId={project.id} canManage={canManage} />

      <ProjectNumbers projectId={project.id} limits={limits} />

      <Card title="Resources">
        <dl className="grid gap-x-6 gap-y-3 text-sm sm:grid-cols-[max-content_1fr]">
          <dt className="text-fg-muted">Server</dt>
          <dd>{project.nodeName || "Not placed yet"}</dd>
          <dt className="text-fg-muted">User on the server</dt>
          <dd>
            {project.name} (UID {project.uid})
          </dd>
          <dt className="text-fg-muted">Home</dt>
          <dd className="break-all font-mono text-xs leading-5">{project.home}</dd>
          {limits && (
            <>
              <dt className="text-fg-muted">CPU</dt>
              <dd>{formatCpu(limits.cpuPercent)}</dd>
              <dt className="text-fg-muted">Memory</dt>
              <dd>{formatBytes(limits.memoryBytes)}</dd>
              <dt className="text-fg-muted">Processes</dt>
              <dd>{limits.processes}</dd>
            </>
          )}
          <dt className="text-fg-muted">Created</dt>
          <dd>{formatTime(project.createdAt)}</dd>
        </dl>
      </Card>
    </div>
  );
}
