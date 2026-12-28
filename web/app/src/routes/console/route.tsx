// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute, Link, Outlet, useLocation } from "@tanstack/react-router";
import { AreaShell } from "../../components/AreaShell.tsx";
import { GoHome } from "../../components/Home.tsx";
import { SignedIn } from "../../components/SignedIn.tsx";
import { StepUpProvider } from "../../components/StepUp.tsx";
import { UserMenu } from "../../components/UserMenu.tsx";
import { useAi } from "../../lib/ai.ts";
import { consoleNav } from "../../lib/nav.ts";
import { can, isStaff, Permission, useCurrentUser } from "../../lib/session.ts";
import { useInstallation } from "../../lib/setup.ts";
import { useWaitingTickets } from "../../lib/support.ts";

export const Route = createFileRoute("/console")({ component: ConsoleLayout });

/** The Admin console frame. Only staff see it: others belong in the panel. */
function ConsoleLayout() {
  const installation = useInstallation();
  const path = useLocation({ select: (l) => l.pathname });
  const user = useCurrentUser().data;
  const ai = useAi(user);
  const tickets = useWaitingTickets(user);
  return (
    <SignedIn area="/console">
      {(me) =>
        !isStaff(me) ? (
          <GoHome me={me} />
        ) : (
          <StepUpProvider>
            <AreaShell
              area="Admin console"
              nav={consoleNav(me, installation.data, ai?.ready, tickets)}
              account={<UserMenu user={me.user} accountPage="/console/account" />}
            >
              {installation.data &&
                !installation.data.setupFinished &&
                path !== "/console" &&
                path !== "/console/setup" && (
                  <div className="mb-6">
                    <Notice tone="info">
                      Setup is not finished.{" "}
                      {can(me, Permission.SettingsManage) ? (
                        <Link to="/console/setup" className="underline underline-offset-4">
                          Continue setup
                        </Link>
                      ) : (
                        "An owner or a system administrator needs to finish it."
                      )}
                    </Notice>
                  </div>
                )}
              <Outlet />
            </AreaShell>
          </StepUpProvider>
        )
      }
    </SignedIn>
  );
}
