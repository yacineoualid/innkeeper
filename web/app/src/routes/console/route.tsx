// SPDX-License-Identifier: AGPL-3.0-only

import type { GetCurrentUserResponse } from "@innkeeper/api";
import { Notice } from "@innkeeper/ui";
import { createFileRoute, Link, Outlet, useLocation } from "@tanstack/react-router";
import { AreaShell } from "../../components/AreaShell.tsx";
import { GoHome } from "../../components/Home.tsx";
import { PlaceCard } from "../../components/PlaceCard.tsx";
import { SignedIn } from "../../components/SignedIn.tsx";
import { StepUpProvider } from "../../components/StepUp.tsx";
import { useStaffMenu } from "../../lib/menu.ts";
import { resellerNav } from "../../lib/nav.ts";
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
  const staffMenu = useStaffMenu(user);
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
              home="/console"
              menu={resellerNav(
                side,
                installation.data?.features.includes(Feature.Support),
                tickets,
                side.can(Permission.SalesRead) || (could && "begin"),
              )}
              place={(slim) => <WhichReseller slim={slim} me={me} />}
              account={{ user: me.user, page: "/console/account" }}
              brief
            >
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
              home="/console"
              menu={staffMenu}
              account={{ user: me.user, page: "/console/account" }}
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

/** For whom somebody works at the moment. Those who work for several resellers change here. */
function WhichReseller({ slim, me }: { slim: boolean; me: GetCurrentUserResponse }) {
  const side = useSide();
  return (
    <PlaceCard
      slim={slim}
      what="You work for"
      here={{ id: side.resellerId, name: side.name }}
      places={resellersOf(me).map((r) => ({ id: r.customerId, name: r.name }))}
      onChoose={side.choose}
    />
  );
}
