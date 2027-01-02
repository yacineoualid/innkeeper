// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { useEffect } from "react";
import { HostDay } from "../../components/overview/HostDay.tsx";
import { ResellerOverview } from "../../components/resellers/ResellerOverview.tsx";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";
import { useInstallation } from "../../lib/setup.ts";
import { useSide } from "../../lib/side.tsx";

export const Route = createFileRoute("/console/")({ component: Overview });

function Overview() {
  const { resellerId } = useSide();
  return resellerId === "" ? <HostOverview /> : <ResellerOverview />;
}

function HostOverview() {
  const me = useCurrentUser().data;
  const installation = useInstallation().data;
  const navigate = useNavigate();
  const settingUp = installation !== undefined && !installation.setupFinished;
  const canSetUp = can(me, Permission.SettingsManage);

  // Until setup is finished, those who can finish it land on the wizard.
  useEffect(() => {
    if (settingUp && canSetUp) void navigate({ to: "/console/setup", replace: true });
  }, [settingUp, canSetUp, navigate]);

  if (settingUp && canSetUp) return null;
  return (
    <div className="flex flex-col gap-5">
      {settingUp && (
        <Notice tone="info">
          Setup is not finished yet. An owner or a system administrator needs to finish it.
        </Notice>
      )}
      <HostDay />
    </div>
  );
}
