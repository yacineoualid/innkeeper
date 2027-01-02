// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { Settings } from "../../components/setup/Settings.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/console/settings")({ component: SettingsPage });

function SettingsPage() {
  const me = useCurrentUser().data;
  if (!can(me, Permission.SettingsRead))
    return <Notice tone="warning">Your role does not include settings.</Notice>;
  return <Settings />;
}
