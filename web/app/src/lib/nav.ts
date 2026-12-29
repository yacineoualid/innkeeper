// SPDX-License-Identifier: AGPL-3.0-only

import type { GetCurrentUserResponse, GetInstallationResponse } from "@innkeeper/api";
import type { NavItem } from "../components/AreaShell.tsx";
import { can, customersWith, isStaff, Permission } from "./session.ts";
import { Feature } from "./setup.ts";
import { resellersOf, type Side } from "./side.tsx";

/**
 * The console's sections, by the user's permissions and the features of the
 * installation's profile. Items without a path are planned.
 */
export function consoleNav(
  me: GetCurrentUserResponse | undefined,
  installation: GetInstallationResponse | undefined,
  /** Whether there is a language model to ask. Without one, there is no word of it. */
  ai = false,
  /** How many tickets wait for the host. */
  tickets = 0,
): NavItem[] {
  const has = (feature: string) => installation?.features.includes(feature) ?? false;
  const settingUp = installation !== undefined && !installation.setupFinished;
  return [
    { label: "Overview", to: "/console" },
    ...(ai ? [{ label: "Ask", to: "/console/ask" }] : []),
    ...(settingUp && can(me, Permission.SettingsManage)
      ? [{ label: "Finish setup", to: "/console/setup" }]
      : []),
    ...(can(me, Permission.NodesRead)
      ? [
          { label: "Servers", to: "/console/servers" },
          { label: "Advice", to: "/console/advice" },
          { label: "Guard", to: "/console/guard" },
          { label: "Updates", to: "/console/updates" },
        ]
      : []),
    ...(can(me, Permission.HostingRead)
      ? [
          { label: "Projects", to: "/panel" },
          { label: "Hosting accounts", to: "/console/accounts" },
          { label: "Domains", to: "/console/domains" },
        ]
      : []),
    ...(can(me, Permission.NodesManage) ? [{ label: "Moves", to: "/console/moves" }] : []),
    ...(has(Feature.Customers) && can(me, Permission.CustomersRead)
      ? [{ label: "Customers", to: "/console/customers" }]
      : []),
    ...(has(Feature.Customers) && can(me, Permission.ProjectsManage)
      ? [{ label: "Reports", to: "/console/reports" }]
      : []),
    ...(has(Feature.Resellers) && can(me, Permission.CustomersRead)
      ? [{ label: "Resellers", to: "/console/resellers" }]
      : []),
    ...(has(Feature.Customers) && can(me, Permission.PlansRead)
      ? [{ label: "Plans", to: "/console/plans" }]
      : []),
    ...(has(Feature.Commerce) && can(me, Permission.SalesRead)
      ? [{ label: "Sales", to: "/console/sales", sections: true }]
      : []),
    ...(has(Feature.Support) && can(me, Permission.SupportRead)
      ? [{ label: "Support", to: "/console/support", sections: true, waits: tickets }]
      : []),
    ...(has(Feature.Support) && can(me, Permission.AnswersManage)
      ? [{ label: "Help and news", to: "/console/answers", sections: true }]
      : []),
    ...(has(Feature.Customers) && can(me, Permission.BrandsManage)
      ? [{ label: "Brands", to: "/console/brands" }]
      : []),
    ...(can(me, Permission.StaffRead) ? [{ label: "Staff and roles", to: "/console/staff" }] : []),
    ...(can(me, Permission.StaffManage) ? [{ label: "Programs", to: "/console/programs" }] : []),
    ...(can(me, Permission.AuditRead) ? [{ label: "Audit log", to: "/console/audit" }] : []),
    ...(can(me, Permission.JobsRead) ? [{ label: "Jobs", to: "/console/jobs" }] : []),
    { label: "Your account", to: "/console/account" },
    ...(can(me, Permission.SettingsRead) ? [{ label: "Settings", to: "/console/settings" }] : []),
  ];
}

/** The console's sections for a reseller's people: what is theirs, and nothing of the host's. */
export function resellerNav(
  side: Side,
  /** Whether customers can ask here. */
  support = false,
  /** How many tickets wait for them. */
  tickets = 0,
  /** Whether they sell here, or could begin to. */
  sales = false,
): NavItem[] {
  return [
    { label: "Overview", to: "/console" },
    ...(side.can(Permission.CustomersRead)
      ? [{ label: "Customers", to: "/console/customers" }]
      : []),
    ...(side.can(Permission.ProjectsRead)
      ? [
          { label: "Projects", to: "/console/accounts" },
          { label: "Domains", to: "/console/domains" },
        ]
      : []),
    ...(side.can(Permission.PlansRead) ? [{ label: "Plans", to: "/console/plans" }] : []),
    ...(sales ? [{ label: "Sales", to: "/console/sales", sections: true }] : []),
    ...(support && side.can(Permission.SupportRead)
      ? [{ label: "Support", to: "/console/support", sections: true, waits: tickets }]
      : []),
    ...(side.can(Permission.BrandsManage)
      ? [{ label: "Name and look", to: "/console/brands" }]
      : []),
    ...(side.can(Permission.ProgramsManage)
      ? [{ label: "Programs", to: "/console/programs" }]
      : []),
    { label: "What is your own", to: "/panel" },
    { label: "Your account", to: "/console/account" },
  ];
}

/**
 * The Customer panel's sections (P1 plan, decision D1), by who looks.
 */
export function panelNav(
  me: GetCurrentUserResponse | undefined,
  installation: GetInstallationResponse | undefined,
  /** Whether they have a domain here. */
  domains = false,
  /** Whether they can ask for help here or have done so, and how many answers wait for them. */
  help?: { offered: boolean; tickets: number; answered: number },
): NavItem[] {
  const has = (feature: string) => installation?.features.includes(feature) ?? false;
  const projects = { label: "Projects", to: "/panel" };
  if (me && !isStaff(me)) {
    return [
      projects,
      ...(resellersOf(me).length > 0
        ? [
            {
              label: resellersOf(me).some((r) => r.reseller) ? "Your customers" : "What you sold",
              to: "/console",
            },
          ]
        : []),
      ...(has(Feature.Commerce) && customersWith(me, Permission.BillingRead).length > 0
        ? [
            { label: "What you have", to: "/panel/products" },
            ...(domains ? [{ label: "Domains", to: "/panel/domains" }] : []),
            { label: "Bills", to: "/panel/bills" },
          ]
        : []),
      ...(customersWith(me, Permission.PeopleRead).length > 0
        ? [{ label: "People", to: "/panel/people" }]
        : []),
      ...(customersWith(me, Permission.ProgramsManage).length > 0
        ? [{ label: "Programs", to: "/panel/programs" }]
        : []),
      ...(!me.look && help && (help.offered || help.tickets > 0)
        ? [{ label: "Help", to: "/panel/help", sections: true, waits: help.answered }]
        : []),
      // Whoever looks as a customer has their own account elsewhere.
      ...(me.look ? [] : [{ label: "Your account", to: "/panel/account" }]),
    ];
  }
  return [projects, ...(me ? [{ label: "Admin console", to: "/console" }] : [])];
}
