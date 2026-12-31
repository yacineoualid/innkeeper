// SPDX-License-Identifier: AGPL-3.0-only

import type { Account } from "@innkeeper/api";
import { createFileRoute, Outlet, useNavigate, useParams } from "@tanstack/react-router";
import { useEffect } from "react";
import { AreaShell } from "../../components/AreaShell.tsx";
import { AddressNotice } from "../../components/account/Address.tsx";
import { FirstPasskeyNotice } from "../../components/account/FirstPasskey.tsx";
import { LookBar } from "../../components/customers/LookBar.tsx";
import { PlaceCard } from "../../components/PlaceCard.tsx";
import { SignedIn } from "../../components/SignedIn.tsx";
import { StepUpProvider } from "../../components/StepUp.tsx";
import { useHasDomains } from "../../lib/domains.ts";
import { useStaffMenu } from "../../lib/menu.ts";
import { panelNav } from "../../lib/nav.ts";
import { useNeeds, waitingIn } from "../../lib/needs.ts";
import { keepProject, useFreePlace, useOwnProjects } from "../../lib/own.ts";
import { isStaff, useCurrentUser } from "../../lib/session.ts";
import { useInstallation } from "../../lib/setup.ts";
import { useHelp } from "../../lib/support.ts";

export const Route = createFileRoute("/panel")({ component: PanelLayout });

/**
 * The Customer panel frame (P1 plan, decision D1): where projects and their
 * sites are managed, by the staff and by customers. Customers have the menu
 * of their project here, and the staff that of the console. Only signed-in
 * users see it.
 */
function PanelLayout() {
  const installation = useInstallation();
  const domains = useHasDomains();
  const help = useHelp();
  const staffMenu = useStaffMenu(useCurrentUser().data);
  const { projectId } = useParams({ strict: false });
  const { all, here, id, reads } = useOwnProjects(projectId);
  const shown = here?.id;
  // Which one it is stays, also on the pages that belong to all of them.
  useEffect(() => {
    if (projectId && shown === projectId) keepProject(projectId);
  }, [projectId, shown]);
  return (
    <SignedIn area="/panel">
      {(me) => (
        <StepUpProvider>
          <AreaShell
            area={isStaff(me) ? "Admin console" : "Customer panel"}
            home={isStaff(me) ? "/console" : "/panel"}
            menu={
              isStaff(me)
                ? staffMenu
                : panelNav(me, installation.data, { project: id, reads, domains, help })
            }
            place={here && ((slim) => <WhichProject slim={slim} here={here} all={all} />)}
            account={
              me.look
                ? undefined
                : { user: me.user, page: isStaff(me) ? "/console/account" : "/panel/account" }
            }
            above={me.look && <LookBar look={me.look} />}
            brief={!isStaff(me)}
            projectId={isStaff(me) ? projectId : id}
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

/** At which project somebody looks. Whoever has one does not read that it is one. */
function WhichProject({ slim, here, all }: { slim: boolean; here: Account; all: Account[] }) {
  const navigate = useNavigate();
  const free = useFreePlace();
  const needs = useNeeds().data?.needs;
  // Whose they are matters to those who are with several.
  const several = new Set(all.map((a) => a.customerId)).size > 1;
  const place = (a: Account) => ({
    id: a.id,
    name: a.name,
    detail: (several && a.customerName) || a.planName || undefined,
    waits: waitingIn(needs, a.id),
  });
  return (
    <PlaceCard
      slim={slim}
      what="Your projects"
      here={place(here)}
      places={all.map(place)}
      onChoose={(id) =>
        void navigate({
          to: "/panel/projects/$projectId/{-$section}/{-$item}/{-$part}",
          // The same section there. A site of this one is none of that one's.
          params: { projectId: id, item: undefined, part: undefined },
        })
      }
      more={
        all.length > 1 || free
          ? {
              label: free ? "New project" : "All projects",
              onSelect: () => void navigate({ to: "/panel", search: { list: true } }),
            }
          : undefined
      }
    />
  );
}
