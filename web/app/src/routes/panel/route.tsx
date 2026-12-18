// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute, Outlet } from "@tanstack/react-router";
import { AreaShell } from "../../components/AreaShell.tsx";
import { SignedIn } from "../../components/SignedIn.tsx";
import { StepUpProvider } from "../../components/StepUp.tsx";
import { UserMenu } from "../../components/UserMenu.tsx";
import { panelNav } from "../../lib/nav.ts";
import { useInstallation } from "../../lib/setup.ts";

export const Route = createFileRoute("/panel")({ component: PanelLayout });

/**
 * The Customer panel frame (P1 plan, decision D1): where a server's
 * projects and their sites are managed. Only signed-in users see it.
 */
function PanelLayout() {
  const installation = useInstallation();
  return (
    <SignedIn area="/panel">
      {(me) => (
        <StepUpProvider>
          <AreaShell
            area="Customer panel"
            nav={panelNav(me, installation.data)}
            account={<UserMenu user={me.user} />}
          >
            <Outlet />
          </AreaShell>
        </StepUpProvider>
      )}
    </SignedIn>
  );
}
