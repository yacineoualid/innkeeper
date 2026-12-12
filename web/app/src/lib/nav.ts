// SPDX-License-Identifier: AGPL-3.0-only

import type { GetCurrentUserResponse } from "@innkeeper/api";
import type { NavItem } from "../components/AreaShell.tsx";
import { can, Permission } from "./session.ts";

/** The console's sections. Items without a path are planned. */
export function consoleNav(me: GetCurrentUserResponse | undefined): NavItem[] {
  return [
    { label: "Overview", to: "/console" },
    ...(can(me, Permission.NodesRead) ? [{ label: "Servers", to: "/console/servers" }] : []),
    { label: "Sites and apps", milestone: "P1" },
    ...(can(me, Permission.HostingRead)
      ? [{ label: "Hosting accounts", to: "/console/accounts" }]
      : []),
    { label: "Customers and billing", milestone: "P3" },
    { label: "Support", milestone: "P3" },
    ...(can(me, Permission.StaffRead) ? [{ label: "Staff and roles", to: "/console/staff" }] : []),
    ...(can(me, Permission.AuditRead) ? [{ label: "Audit log", to: "/console/audit" }] : []),
    ...(can(me, Permission.JobsRead) ? [{ label: "Jobs", to: "/console/jobs" }] : []),
    { label: "Your account", to: "/console/account" },
    { label: "Settings", milestone: "P0" },
  ];
}
