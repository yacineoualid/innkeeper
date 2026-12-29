// SPDX-License-Identifier: AGPL-3.0-only

import type { GetCurrentUserResponse } from "@innkeeper/api";
import { Notice, SelectField } from "@innkeeper/ui";
import { createFileRoute, Link, Outlet, useLocation } from "@tanstack/react-router";
import { AreaShell } from "../../components/AreaShell.tsx";
import { GoHome } from "../../components/Home.tsx";
import { SignedIn } from "../../components/SignedIn.tsx";
import { StepUpProvider } from "../../components/StepUp.tsx";
import { UserMenu } from "../../components/UserMenu.tsx";
import { useAi } from "../../lib/ai.ts";
import { consoleNav, resellerNav } from "../../lib/nav.ts";
import { useReseller } from "../../lib/resellers.ts";
import { can, isStaff, Permission, useCurrentUser } from "../../lib/session.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import { resellersOf, SideProvider, useSide } from "../../lib/side.tsx";
import { useWaitingTickets } from "../../lib/support.ts";

export const Route = createFileRoute("/console")({ component: ConsoleLayout });

/**
 * The console's frame. The staff see all of it, and a reseller's people what is theirs (ADR-0068).
 * Others belong in the panel.
 */
function ConsoleLayout() {
  return (
    <SideProvider>
      <Frame />
    </SideProvider>
  );
}

function Frame() {
  const side = useSide();
  const installation = useInstallation();
  const path = useLocation({ select: (l) => l.pathname });
  const user = useCurrentUser().data;
  const ai = useAi(user);
  const tickets = useWaitingTickets(user, side);
  // Whoever does not sell yet, and could begin to.
  const asks = side.can(Permission.BrandsManage) && side.firmId === "";
  const could = useReseller(asks ? side.resellerId : "").data?.reseller?.plan?.sells ?? false;
  return (
    <SignedIn area="/console">
      {(me) =>
        side.resellerId !== "" ? (
          <StepUpProvider>
            <AreaShell
              area={side.former ? "What you sold" : "Your customers"}
              nav={resellerNav(
                side,
                installation.data?.features.includes(Feature.Support),
                tickets,
                could || side.can(Permission.SalesRead),
              )}
              account={<UserMenu user={me.user} accountPage="/console/account" />}
              brief
            >
              <WhichReseller me={me} />
              {side.stopped && path !== "/console" && (
                <div className="mb-6">
                  <Notice tone="warning">
                    Your host has stopped this for now, so you can change nothing here.{" "}
                    <Link to="/console" className="underline underline-offset-4">
                      Read why
                    </Link>
                  </Notice>
                </div>
              )}
              {/* Another reseller's lists and forms are not those of this one. */}
              <Outlet key={side.resellerId} />
            </AreaShell>
          </StepUpProvider>
        ) : !isStaff(me) ? (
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

/** For whom somebody works at the moment, if they work for several resellers. */
function WhichReseller({ me }: { me: GetCurrentUserResponse }) {
  const side = useSide();
  const all = resellersOf(me);
  if (all.length < 2) return null;
  return (
    <div className="mb-6 max-w-sm">
      <SelectField
        label="You work for"
        value={side.resellerId}
        onChange={(e) => side.choose(e.target.value)}
      >
        {all.map((r) => (
          <option key={r.customerId} value={r.customerId}>
            {r.name}
          </option>
        ))}
      </SelectField>
    </div>
  );
}
