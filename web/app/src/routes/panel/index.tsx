// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { NewProject } from "../../components/panel/NewProject.tsx";
import { ProjectList } from "../../components/panel/ProjectList.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/panel/")({ component: ProjectsPage });

function ProjectsPage() {
  const me = useCurrentUser().data;
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Projects</h1>
        <p className="text-fg-muted">
          Each project has its own user on its server, with its own files and limits, so one project
          cannot reach another. Its sites and apps live in it.
        </p>
      </div>
      {can(me, Permission.HostingRead) ? (
        <>
          <ProjectList />
          {can(me, Permission.ProjectsManage) && <NewProject />}
        </>
      ) : (
        <Notice tone="warning">Your role does not include projects.</Notice>
      )}
    </div>
  );
}
