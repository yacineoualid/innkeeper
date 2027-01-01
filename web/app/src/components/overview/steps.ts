// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  BackupService,
  HostingService,
  NodeRole,
  NodeService,
  PlanService,
  SetupService,
  TeamService,
} from "@innkeeper/api";
import { can, Permission, useCurrentUser } from "../../lib/session.ts";
import { Feature, panelAddress, useInstallation } from "../../lib/setup.ts";
import { kitAdvice } from "../backups/OwnBackup.tsx";

/** Something to do once, before all of it works as it should. */
export interface Step {
  label: string;
  hint: string;
  to: string;
  /** The group there, of the settings. */
  hash?: string;
  done: boolean;
}

/**
 * The first things to do after setup, and what every host needs some day, as far as the role sees it. Nothing
 * as long as it is not known of all: nobody is to read of a step that is done a moment later.
 */
export function useSteps(host: string): Step[] | undefined {
  const me = useCurrentUser().data;
  const installation = useInstallation().data;
  const canNodes = can(me, Permission.NodesRead);
  const canHosting = can(me, Permission.HostingRead);
  const canStaff = can(me, Permission.StaffRead);
  const customers = installation?.features.includes(Feature.Customers) ?? false;
  const canPlans = customers && can(me, Permission.PlansRead);
  const canSettings = can(me, Permission.SettingsRead);
  const canBackups = can(me, Permission.ProjectsRead);
  const nodes = useQuery(NodeService.method.listNodes, {}, { enabled: canNodes });
  const accounts = useQuery(HostingService.method.listAccounts, {}, { enabled: canHosting });
  const plans = useQuery(PlanService.method.listPlans, {}, { enabled: canPlans });
  const members = useQuery(TeamService.method.listMembers, {}, { enabled: canStaff });
  const invitations = useQuery(TeamService.method.listInvitations, {}, { enabled: canStaff });
  const backups = useQuery(
    BackupService.method.listBackupProblems,
    {},
    { enabled: canBackups, retry: false },
  );
  const own = useQuery(
    BackupService.method.getOwnBackup,
    {},
    { enabled: canSettings && !!backups.data?.hasPlace, retry: false },
  );
  const setup = useQuery(SetupService.method.getSetup, {}, { enabled: canSettings, retry: false });
  // One that is not asked for is pending for good, and is not waited for.
  const open = [nodes, accounts, plans, members, invitations, backups, own, setup];
  if (!me || !installation || open.some((q) => q.isLoading)) return undefined;

  const items: Step[] = [];
  if (canSettings) {
    const address = panelAddress(host);
    items.push({
      label: "Give the panel a domain of its own",
      hint: {
        own: `It is at ${host}.`,
        free: `${host} is a name of a free service that Innkeeper does not run. Settings says how.`,
        none: "It has no address, and is reached through an SSH tunnel. Settings says how.",
      }[address],
      to: "/console/settings",
      hash: "installation",
      done: address === "own",
    });
  }
  if (canNodes) {
    items.push({
      label: "Add a web server",
      hint: "This server, or another one that joins with the web role.",
      to: "/console/servers",
      done: nodes.data?.nodes.some((n) => n.roles.includes(NodeRole.WEB)) ?? false,
    });
  }
  if (canPlans) {
    items.push({
      label: "Make your plans",
      hint: "What a project may have and use. There are three to begin with.",
      to: "/console/plans",
      done: (plans.data?.plans.length ?? 0) > 0,
    });
  }
  if (canHosting) {
    // Where customers have accounts, staff make them in the console.
    items.push({
      ...(customers
        ? {
            label: "Create a hosting account",
            hint: "A Linux user with limits on CPU, memory and processes.",
            to: "/console/accounts",
          }
        : {
            label: "Make a project",
            hint: "A place for sites and apps, apart from other projects.",
            to: "/panel",
          }),
      done: (accounts.data?.accounts.length ?? 0) > 0,
    });
  }
  if (canStaff) {
    items.push({
      label: "Invite your team",
      hint: "Each person signs in with their own passkey and role.",
      to: "/console/staff",
      done:
        (members.data?.members.length ?? 0) > 1 || (invitations.data?.invitations.length ?? 0) > 0,
    });
  }
  if (canSettings && setup.data) {
    items.push({
      label: "Let Innkeeper write emails",
      hint: "Through a relay. Without one, nobody hears of it when something breaks, and nobody gets an invitation by email.",
      to: "/console/settings",
      hash: "email",
      done: !!setup.data.setup?.answers?.email?.host,
    });
  }
  if (canSettings && backups.data) {
    items.push({
      label: "Choose a place for backups",
      hint: "Until then, nothing is backed up.",
      to: "/console/settings",
      hash: "backups",
      done: backups.data.hasPlace,
    });
  }
  if (own.data?.place) {
    const advice = kitAdvice(own.data);
    items.push({
      label: "Take the recovery kit",
      hint: advice,
      to: "/console/settings",
      hash: "backups",
      done: advice === "",
    });
  }
  return items;
}
