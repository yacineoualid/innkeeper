// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute } from "@tanstack/react-router";
import { Notice } from "../../components/Form.tsx";
import { Wizard } from "../../components/setup/Wizard.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/setup")({ component: SetupPage });

function SetupPage() {
  const me = useCurrentUser().data;
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Set up Innkeeper</h1>
        <p className="text-fg-muted">
          A few questions about this installation. Each step is saved when you continue, so you can
          stop and come back.
        </p>
      </div>
      {can(me, Permission.SettingsManage) ? (
        <Wizard email={me?.user?.email ?? ""} />
      ) : (
        <Notice tone="warning">
          Only owners and system administrators can set up the installation.
        </Notice>
      )}
    </div>
  );
}
