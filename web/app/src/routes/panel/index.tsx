// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Account, HostingService } from "@innkeeper/api";
import { Notice } from "@innkeeper/ui";
import { createFileRoute, Navigate } from "@tanstack/react-router";
import { useState } from "react";
import { ForYou } from "../../components/panel/ForYou.tsx";
import { NewProject } from "../../components/panel/NewProject.tsx";
import { NewInPlaces } from "../../components/panel/OwnProjects.tsx";
import { ProjectList } from "../../components/panel/ProjectList.tsx";
import { onlyProject } from "../../lib/own.ts";
import { can, isStaff, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/panel/")({
  component: FirstPage,
  // With one project, the list is there for whoever wants to make another.
  validateSearch: (search): { list?: true } => (search.list ? { list: true } : {}),
});

/**
 * Leads whoever has one project to it. For them, there is no list, and no word of it. That is decided when
 * they come: nobody is led away from the list because another project has just gone from it.
 */
function FirstPage() {
  const me = useCurrentUser().data;
  const { list } = Route.useSearch();
  const own = !!me && !isStaff(me);
  const { data, error } = useQuery(HostingService.method.listAccounts, {}, { enabled: own });
  const [first, setFirst] = useState<Account[]>();
  if (data && !first) setFirst(data.accounts);
  if (own && !list) {
    if (!data && !error) return <p className="text-fg-muted">Loading…</p>;
    const only = onlyProject(first);
    if (only) {
      return (
        <Navigate
          to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
          params={{ projectId: only.id }}
          replace
        />
      );
    }
  }
  return <ProjectsPage />;
}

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
      <ForYou />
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
