// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { ProjectPage } from "../../components/panel/ProjectPage.tsx";
import { loadSection } from "../../components/panel/sections.ts";
import { can, isStaff, Permission, useCurrentUser } from "../../lib/session.ts";

/**
 * One route for all sections, so that going from one to another keeps the page. In that of the sites, the next
 * part is the name of a site, and the last one of its settings.
 */
export const Route = createFileRoute("/panel/projects/$projectId/{-$section}/{-$item}/{-$part}")({
  // Not waited for: the page is there at once, and says that the rest is on its way.
  loader: ({ params }) => loadSection(params.section, params.item),
  component: Project,
});

function Project() {
  const { projectId, section, item, part } = Route.useParams();
  const me = useCurrentUser().data;
  // Which projects a customer has, the control plane knows.
  return isStaff(me) && !can(me, Permission.HostingRead) ? (
    <Notice tone="warning">Your role does not include projects.</Notice>
  ) : (
    <ProjectPage key={projectId} id={projectId} section={section} item={item} part={part} />
  );
}
