// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { SettingsView } from "../../components/setup/SettingsView.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/settings")({ component: SettingsPage });

function SettingsPage() {
  const me = useCurrentUser().data;
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">Settings</h1>
        <p className="text-fg-muted">
          The installation's profile and the answers from setup. Secrets are stored encrypted and
          never shown.
        </p>
      </div>
      {can(me, Permission.SettingsRead) ? (
        <SettingsView
          canManage={can(me, Permission.SettingsManage)}
          canTakeKit={can(me, Permission.RecoveryKit)}
          canUseAi={can(me, Permission.AiUse)}
        />
      ) : (
        <Notice tone="warning">Your role does not include settings.</Notice>
      )}
    </div>
  );
}
