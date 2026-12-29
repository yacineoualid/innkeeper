// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute, Outlet } from "@tanstack/react-router";
import { AreaShell } from "../../components/AreaShell.tsx";
import { AddressNotice } from "../../components/account/Address.tsx";
import { FirstPasskeyNotice } from "../../components/account/FirstPasskey.tsx";
import { LookBar } from "../../components/customers/LookBar.tsx";
import { SignedIn } from "../../components/SignedIn.tsx";
import { StepUpProvider } from "../../components/StepUp.tsx";
import { UserMenu } from "../../components/UserMenu.tsx";
import { useHasDomains } from "../../lib/domains.ts";
import { panelNav } from "../../lib/nav.ts";
import { isStaff } from "../../lib/session.ts";
import { useInstallation } from "../../lib/setup.ts";
import { useHelp } from "../../lib/support.ts";

export const Route = createFileRoute("/panel")({ component: PanelLayout });

/**
 * The Customer panel frame (P1 plan, decision D1): where projects and their
 * sites are managed, by the staff and by customers. Only signed-in users see
 * it.
 */
function PanelLayout() {
  const installation = useInstallation();
  const domains = useHasDomains();
  const help = useHelp();
  return (
    <SignedIn area="/panel">
      {(me) => (
        <StepUpProvider>
          {me.look && <LookBar look={me.look} />}
          <AreaShell
            area="Customer panel"
            nav={panelNav(me, installation.data, domains, help)}
            account={
              !me.look && (
                <UserMenu
                  user={me.user}
                  accountPage={isStaff(me) ? "/console/account" : "/panel/account"}
                />
              )
            }
            brief={!isStaff(me)}
          >
            {!me.look && me.cameFrom && !me.hasPasskey ? (
              <div className="mb-6">
                <FirstPasskeyNotice cameFrom={me.cameFrom} />
              </div>
            ) : (
              !me.emailConfirmed &&
              !me.look && (
                <div className="mb-6">
                  <AddressNotice email={me.user.email} asked={me.cameFrom === ""} />
                </div>
              )
            )}
            <Outlet />
          </AreaShell>
        </StepUpProvider>
      )}
    </SignedIn>
  );
}
