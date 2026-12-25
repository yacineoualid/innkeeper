// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { NewProject } from "../../components/panel/NewProject.tsx";
import { NewInPlaces } from "../../components/panel/OwnProjects.tsx";
import { ProjectList } from "../../components/panel/ProjectList.tsx";
import { can, isStaff, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/panel/")({ component: ProjectsPage });

function ProjectsPage() {
  const me = useCurrentUser().data;
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Projects</h1>
        <p className="text-fg-muted">
          A project holds sites and apps, with files, databases and limits of its own. One project
          cannot reach another.
        </p>
      </div>
      {me && isStaff(me) && !can(me, Permission.HostingRead) ? (
        <Notice tone="warning">Your role does not include projects.</Notice>
      ) : me && !isStaff(me) && me.customers.length === 0 && !me.guest ? (
        <Notice tone="warning">
          You have no access to any project now. Whoever invited you can invite you again.
        </Notice>
      ) : (
        <>
          <ProjectList />
          {can(me, Permission.ProjectsManage) && <NewProject />}
          <NewInPlaces />
        </>
      )}
    </div>
  );
}
