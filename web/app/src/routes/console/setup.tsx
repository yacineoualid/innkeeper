// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute, Link } from "@tanstack/react-router";
import { AuthLayout } from "../../components/AuthLayout.tsx";
import { Wizard } from "../../components/setup/Wizard.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/setup")({ component: SetupPage });

function SetupPage() {
  const me = useCurrentUser().data;
  if (can(me, Permission.SettingsManage)) return <Wizard />;
  return (
    <AuthLayout title="Set up Innkeeper">
      <div className="flex flex-col gap-4">
        <Notice tone="warning">
          Only owners and system administrators can set up the installation.
        </Notice>
        <Link to="/console" className="underline underline-offset-4">
          Go to the overview
        </Link>
      </div>
    </AuthLayout>
  );
}
