// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { AccountList } from "../../components/hosting/AccountList.tsx";
import { CreateAccount } from "../../components/hosting/CreateAccount.tsx";
import { RemovedProjects } from "../../components/hosting/RemovedProjects.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/accounts")({ component: AccountsPage });

function AccountsPage() {
  const me = useCurrentUser().data;
  const canManage = can(me, Permission.ProjectsManage);
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Hosting accounts</h1>
        <p className="text-fg-muted">
          Each hosting account is a Linux user on a web server, with its own home directory and
          limits on CPU, memory and processes. In the Customer panel, each one is a project, with
          its sites, databases and apps.
        </p>
      </div>
      {can(me, Permission.ProjectsRead) ? (
        <>
          <AccountList canManage={canManage} />
          <RemovedProjects canManage={canManage} />
          {canManage && <CreateAccount />}
        </>
      ) : (
        <Notice tone="warning">Your role does not include hosting accounts.</Notice>
      )}
    </div>
  );
}
