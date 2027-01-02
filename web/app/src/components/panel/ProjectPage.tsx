// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Account, AccountState, AlertKind, HostingService } from "@innkeeper/api";
import { Badge, Kept, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Suspense, useRef } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { describeState, refreshInterval, stateDetail } from "../../lib/hosting.ts";
import { type ProjectSection, projectSection, projectSections } from "../../lib/projects.ts";
import { can, isStaff, Permission, useCurrentUser } from "../../lib/session.ts";
import { ProjectSuspended, SuspendCard } from "../hosting/Suspend.tsx";
import { AlertNotices } from "../monitor/Alerts.tsx";
import { ForYou } from "./ForYou.tsx";
import { HomeHead, ProjectHome } from "./first/Home.tsx";
import { ProjectNav, SectionLink } from "./ProjectNav.tsx";
import { ReturningProject } from "./ReturningProject.tsx";
import {
  AddSite,
  Apps,
  Backups,
  Bases,
  BringPage,
  Domains,
  Email,
  FilesSection,
  LatelyPage,
  PlanAndUse,
  SecuritySection,
  SitePage,
  Sites,
} from "./sections.ts";

/** A project, a section of it at a time: section is the last part of the address. */
export function ProjectPage({
  id,
  section,
  item,
  part,
}: {
  id: string;
  section?: string;
  /** The site that is open, by its name, and which part of its page. */
  item?: string;
  part?: string;
}) {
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
  const title = staff ? project.name : projectSections.find((s) => s.id === current)?.label;
  // Those begin with what they are about themselves.
  const ownHead =
    current === "lately" ||
    current === "use" ||
    current === "new-site" ||
    current === "email" ||
    current === "domains" ||
    current === "apps" ||
    current === "databases" ||
    current === "files" ||
    current === "backups" ||
    current === "security" ||
    (current === "sites" && (!staff || !!item));
  const Title = ownHead ? "p" : "h1";
  return (
    <div className="flex flex-col gap-6">
      {!staff && first && (
        <>
          <HomeHead project={project} />
          <ForYou />
        </>
      )}
      <div className="flex flex-col gap-2 empty:hidden">
        {staff && back}
        {(staff || (!first && !ownHead)) && (
          <div className="flex flex-wrap items-center gap-3">
            <Title className="text-2xl font-semibold break-words">{title}</Title>
            {staff && <Badge tone={tone}>{label}</Badge>}
          </div>
        )}
        {!staff && project.state !== AccountState.READY && (
          <p>
            <Badge tone={tone}>{label}</Badge>
          </p>
        )}
        <ProjectSuspended project={project} />
        {detail && !returning && project.state !== AccountState.SUSPENDED && (
          <p className="text-sm text-fg-muted">{detail}</p>
        )}
        {/* What they can settle is among what needs them, on the first page. There, only what helps is said. */}
        {!ownHead && (
          <AlertNotices
            accountId={project.id}
            only={!staff && first && canManage ? AlertKind.PROJECT : undefined}
          />
        )}
        {returning && (
          <ReturningProject projectId={project.id} canManage={can(me, Permission.ProjectsManage)} />
        )}
      </div>

      {staff && <ProjectNav projectId={project.id} name={project.name} current={current} />}

      {current ? (
        <Sections
          project={project}
          current={current}
          item={item}
          part={part}
          canManage={canManage}
        />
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
  item,
  part,
  canManage,
}: {
  project: Account;
  current: ProjectSection;
  item?: string;
  part?: string;
  canManage: boolean;
}) {
  const opened = useRef(new Set<ProjectSection>());
  opened.current.add(current);
  // What a new site shall be, as the address said while that page was open: it keeps its answers.
  const wish = useRef<string>(undefined);
  if (current === "new-site") wish.current = item;
  return projectSections
    .filter((s) => opened.current.has(s.id))
    .map((s) => (
      <div key={s.id} hidden={s.id !== current} className="flex flex-col gap-6 [&[hidden]]:hidden">
        {/* What is out of sight has nothing open. */}
        <Kept seen={s.id === current}>
          <Suspense fallback={<p className="text-fg-muted">Loading…</p>}>
            <Section
              id={s.id}
              project={project}
              canManage={canManage}
              item={s.id === "new-site" ? wish.current : s.id === current ? item : undefined}
              part={s.id === current ? part : undefined}
            />
          </Suspense>
        </Kept>
      </div>
    ));
}

function Section({
  id,
  project,
  item,
  part,
  canManage,
}: {
  id: ProjectSection;
  project: Account;
  item?: string;
  part?: string;
  canManage: boolean;
}) {
  const props = { projectId: project.id, canManage };
  switch (id) {
    case "overview":
      return (
        <>
          <ProjectHome project={project} canManage={canManage} />
          <SuspendCard project={project} />
        </>
      );
    case "use":
      return <PlanAndUse project={project} />;
    case "lately":
      return <LatelyPage {...props} />;
    case "sites":
      return item ? <SitePage {...props} name={item} part={part} /> : <Sites {...props} />;
    case "new-site":
      return <AddSite project={project} canManage={canManage} wish={item} />;
    case "domains":
      return <Domains {...props} customerId={project.customerId} item={item} />;
    case "email":
      return <Email {...props} item={item} />;
    case "apps":
      return <Apps project={project} canManage={canManage} item={item} part={part} />;
    case "databases":
      return <Bases project={project} canManage={canManage} item={item} part={part} />;
    case "files":
      return <FilesSection project={project} canManage={canManage} item={item} />;
    case "backups":
      return (
        <Backups
          {...props}
          canTake={project.permissions.includes(Permission.BackupsTake)}
          item={item}
          part={part}
        />
      );
    case "bring":
      return <BringPage project={project} />;
    case "security":
      return <SecuritySection project={project} canManage={canManage} />;
  }
}
