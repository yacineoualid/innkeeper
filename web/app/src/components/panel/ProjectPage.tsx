// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Account, AccountState, AlertKind, HostingService } from "@innkeeper/api";
import { Badge, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useRef } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { describeState, diskLeft, refreshInterval, stateDetail } from "../../lib/hosting.ts";
import { type ProjectSection, projectSection, projectSections } from "../../lib/projects.ts";
import { can, isStaff, Permission, useCurrentUser } from "../../lib/session.ts";
import { ProjectAdviceCard } from "../advice/AdviceList.tsx";
import { ProjectSuspended } from "../hosting/Suspend.tsx";
import { AlertNotices } from "../monitor/Alerts.tsx";
import { SiteRequests } from "../monitor/SiteRequests.tsx";
import { Backups } from "./Backups.tsx";
import { BringPage } from "./Bring.tsx";
import { CatalogueCard } from "./Catalogue.tsx";
import { ContainerAppsCard } from "./ContainerApps.tsx";
import { Databases } from "./Databases.tsx";
import { Domains } from "./Domains.tsx";
import { Email } from "./Email.tsx";
import { FileCheckCard } from "./FileCheck.tsx";
import { FilesCard } from "./Files.tsx";
import { ForYou } from "./ForYou.tsx";
import { FtpAccounts } from "./FtpAccounts.tsx";
import { Guests } from "./Guests.tsx";
import { ProcessesCard } from "./Processes.tsx";
import { ProjectNav, SectionLink } from "./ProjectNav.tsx";
import { ProjectOverview } from "./ProjectOverview.tsx";
import { ReturningProject } from "./ReturningProject.tsx";
import { Sites } from "./Sites.tsx";
import { SshKeys } from "./SshKeys.tsx";
import { TerminalCard } from "./Terminal.tsx";

/** A project, a section of it at a time: section is the last part of the address. */
export function ProjectPage({ id, section }: { id: string; section?: string }) {
  const me = useCurrentUser().data;
  const { data, error, isPending } = useQuery(
    HostingService.method.listAccounts,
    {},
    { refetchInterval: (query) => refreshInterval(query.state.data?.accounts ?? []) },
  );
  const staff = isStaff(me);
  const back = (
    <Link to="/panel" className="text-sm text-fg-muted underline-offset-4 hover:underline">
      {staff ? "All projects" : "To your first page"}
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
  // What a customer's person may do depends on the project.
  const canManage = project.permissions.includes(Permission.HostingManage);
  const { label, tone } = describeState(project.state);
  const detail = stateDetail(project);
  const returning =
    project.state === AccountState.RESTORING || project.state === AccountState.DATA_MISSING;
  const current = projectSection(section);
  // Customers have the sections in the menu, below the project's name.
  const first = !current || current === "overview";
  const title =
    staff || first ? project.name : projectSections.find((s) => s.id === current)?.label;
  return (
    <div className="flex flex-col gap-6">
      {!staff && first && <ForYou />}
      <div className="flex flex-col gap-2">
        {staff && back}
        <div className="flex flex-wrap items-center gap-3">
          <h1 className="text-2xl font-semibold break-words">{title}</h1>
          {(staff || first || project.state !== AccountState.READY) && (
            <Badge tone={tone}>{label}</Badge>
          )}
        </div>
        <ProjectSuspended project={project} />
        {detail && !returning && project.state !== AccountState.SUSPENDED && (
          <p className="text-sm text-fg-muted">{detail}</p>
        )}
        {/* What they can settle is among what needs them, on the first page. There, only what helps is said. */}
        <AlertNotices
          accountId={project.id}
          only={!staff && first && canManage ? AlertKind.PROJECT : undefined}
        />
        {returning && (
          <ReturningProject projectId={project.id} canManage={can(me, Permission.ProjectsManage)} />
        )}
      </div>

      {staff && <ProjectNav projectId={project.id} name={project.name} current={current} />}

      {current ? (
        <Sections project={project} current={current} canManage={canManage} />
      ) : (
        <Notice tone="warning">
          There is no such section. Go to the{" "}
          <SectionLink projectId={project.id} section="overview">
            overview
          </SectionLink>
          .
        </Notice>
      )}
    </div>
  );
}

/**
 * The section that is open, and out of sight those that were: an upload, a
 * terminal or a half-typed form goes on while somebody looks elsewhere.
 */
function Sections({
  project,
  current,
  canManage,
}: {
  project: Account;
  current: ProjectSection;
  canManage: boolean;
}) {
  const opened = useRef(new Set<ProjectSection>());
  opened.current.add(current);
  return projectSections
    .filter((s) => opened.current.has(s.id))
    .map((s) => (
      <div key={s.id} hidden={s.id !== current} className="flex flex-col gap-6 [&[hidden]]:hidden">
        <Section id={s.id} project={project} canManage={canManage} />
      </div>
    ));
}

function Section({
  id,
  project,
  canManage,
}: {
  id: ProjectSection;
  project: Account;
  canManage: boolean;
}) {
  const props = { projectId: project.id, canManage };
  switch (id) {
    case "overview":
      return <ProjectOverview project={project} canManage={canManage} />;
    case "sites":
      return (
        <>
          <Sites {...props} />
          <SiteRequests {...props} />
        </>
      );
    case "domains":
      return <Domains {...props} />;
    case "email":
      return <Email {...props} />;
    case "apps":
      return (
        <>
          {canManage && (
            <CatalogueCard
              {...props}
              memoryLimit={project.limits?.memoryBytes ?? 0n}
              diskLeft={diskLeft(project)}
            />
          )}
          <ProcessesCard {...props} />
          <ContainerAppsCard {...props} />
        </>
      );
    case "databases":
      return <Databases {...props} projectName={project.name} />;
    case "files":
      return (
        <>
          <FilesCard {...props} />
          <TerminalCard {...props} />
          <SshKeys {...props} />
          <FtpAccounts {...props} projectName={project.name} nodeId={project.nodeId} />
          <Guests project={project} />
        </>
      );
    case "backups":
      return <Backups {...props} canTake={project.permissions.includes(Permission.BackupsTake)} />;
    case "bring":
      return <BringPage project={project} />;
    case "security":
      return (
        <>
          <ProjectAdviceCard {...props} />
          <FileCheckCard {...props} projectName={project.name} />
        </>
      );
  }
}
