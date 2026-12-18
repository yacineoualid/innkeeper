// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { ProjectPage } from "../../components/panel/ProjectPage.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/panel/projects/$projectId")({ component: Project });

function Project() {
  const { projectId } = Route.useParams();
  const me = useCurrentUser().data;
  return can(me, Permission.HostingRead) ? (
    <ProjectPage id={projectId} />
  ) : (
    <Notice tone="warning">Your role does not include projects.</Notice>
  );
}
