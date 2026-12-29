// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { AccountList } from "../../components/hosting/AccountList.tsx";
import { CreateAccount } from "../../components/hosting/CreateAccount.tsx";
import { RemovedProjects } from "../../components/hosting/RemovedProjects.tsx";
import { Permission } from "../../lib/session.ts";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/accounts")({ component: AccountsPage });

function AccountsPage() {
  const { can, staff } = useSide();
  const canManage = can(Permission.ProjectsManage);
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">{staff ? "Hosting accounts" : "Projects"}</h1>
        <p className="text-fg-muted">
          {staff
            ? "Each hosting account is a Linux user on a web server, with its own home directory and limits on CPU, memory and processes. In the Customer panel, each one is a project, with its sites, databases and apps."
            : "What your customers have here: each project has its sites, databases and apps, and what its plan says. The page of a project shows it as the customer sees it, and you can work in it."}
        </p>
      </div>
      {can(Permission.ProjectsRead) ? (
        <>
          <AccountList canManage={canManage} />
          <RemovedProjects canManage={canManage} />
          {staff && canManage && <CreateAccount />}
        </>
      ) : (
        <Notice tone="warning">
          Your role does not include {staff ? "hosting accounts" : "projects"}.
        </Notice>
      )}
    </div>
  );
}
