// SPDX-License-Identifier: AGPL-3.0-only

import type { GetCurrentUserResponse, GetInstallationResponse } from "@innkeeper/api";
import type { NavItem } from "../components/AreaShell.tsx";
import { can, customersWith, isStaff, Permission } from "./session.ts";
import { Feature } from "./setup.ts";

/**
 * The console's sections, by the user's permissions and the features of the
 * installation's profile. Items without a path are planned.
 */
export function consoleNav(
  me: GetCurrentUserResponse | undefined,
  installation: GetInstallationResponse | undefined,
  /** Whether there is a language model to ask. Without one, there is no word of it. */
  ai = false,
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
        ]
      : []),
    ...(has(Feature.Customers) && can(me, Permission.CustomersRead)
      ? [{ label: "Customers", to: "/console/customers" }]
      : []),
    ...(has(Feature.Customers) && can(me, Permission.ProjectsManage)
      ? [{ label: "Reports", to: "/console/reports" }]
      : []),
    ...(has(Feature.Customers) && can(me, Permission.PlansRead)
      ? [{ label: "Plans", to: "/console/plans" }]
      : []),
    ...(has(Feature.Commerce) && can(me, Permission.SalesRead)
      ? [{ label: "Sales", to: "/console/sales", sections: true }]
      : []),
    ...(has(Feature.Support) ? [{ label: "Support", milestone: "P3" }] : []),
    ...(can(me, Permission.StaffRead) ? [{ label: "Staff and roles", to: "/console/staff" }] : []),
    ...(can(me, Permission.AuditRead) ? [{ label: "Audit log", to: "/console/audit" }] : []),
    ...(can(me, Permission.JobsRead) ? [{ label: "Jobs", to: "/console/jobs" }] : []),
    { label: "Your account", to: "/console/account" },
    ...(can(me, Permission.SettingsRead) ? [{ label: "Settings", to: "/console/settings" }] : []),
  ];
}

/**
 * The Customer panel's sections (P1 plan, decision D1), by who looks. What is
 * planned, by the features of the installation's profile, is for the staff to
 * know.
 */
export function panelNav(
  me: GetCurrentUserResponse | undefined,
  installation: GetInstallationResponse | undefined,
  /** Whether they have a domain here. */
  domains = false,
): NavItem[] {
  const has = (feature: string) => installation?.features.includes(feature) ?? false;
  const projects = { label: "Projects", to: "/panel" };
  if (me && !isStaff(me)) {
    return [
      projects,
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
      // Whoever looks as a customer has their own account elsewhere.
      ...(me.look ? [] : [{ label: "Your account", to: "/panel/account" }]),
    ];
  }
  return [
    projects,
    { label: "Email", milestone: "P2" },
    ...(has(Feature.Commerce) ? [{ label: "Billing", milestone: "P3" }] : []),
    ...(has(Feature.Support) ? [{ label: "Support", milestone: "P3" }] : []),
    ...(me ? [{ label: "Admin console", to: "/console" }] : []),
  ];
}
