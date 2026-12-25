// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { ProjectPage } from "../../components/panel/ProjectPage.tsx";
import { can, isStaff, Permission, useCurrentUser } from "../../lib/session.ts";

/** One route for all sections, so that going from one to another keeps the page. */
export const Route = createFileRoute("/panel/projects/$projectId/{-$section}")({
  component: Project,
});

function Project() {
  const { projectId, section } = Route.useParams();
  const me = useCurrentUser().data;
  // Which projects a customer has, the control plane knows.
  return isStaff(me) && !can(me, Permission.HostingRead) ? (
    <Notice tone="warning">Your role does not include projects.</Notice>
  ) : (
    <ProjectPage key={projectId} id={projectId} section={section} />
  );
}
