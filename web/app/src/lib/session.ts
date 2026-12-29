// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { AuthService, type GetCurrentUserResponse } from "@innkeeper/api";

/** Permissions named in the API contract (ADR-0010). */
export const Permission = {
  StaffRead: "staff.read",
  StaffManage: "staff.manage",
  AuditRead: "audit.read",
  JobsRead: "jobs.read",
  JobsManage: "jobs.manage",
  NodesRead: "nodes.read",
  NodesManage: "nodes.manage",
  /** What is in projects: customers have it in their own (ADR-0034). */
  HostingRead: "hosting.read",
  HostingManage: "hosting.manage",
  /** Downloading what is in a project's backups, also while it stands still (ADR-0050). */
  BackupsTake: "backups.take",
  /** The projects themselves, such as making and removing them. */
  ProjectsRead: "projects.read",
  ProjectsManage: "projects.manage",
  /** Making and removing projects in a customer's places (ADR-0035). */
  ProjectsMake: "projects.make",
  CustomersRead: "customers.read",
  CustomersManage: "customers.manage",
  BrandsManage: "brands.manage",
  /** What projects may have (ADR-0035). */
  PlansRead: "plans.read",
  PlansManage: "plans.manage",
  /** What is sold, at which prices and by whom (ADR-0045). */
  SalesRead: "sales.read",
  SalesManage: "sales.manage",
  /** What a customer has to pay: its owners have it for their own. */
  BillingRead: "billing.read",
  /** What a customer's bills will say. */
  BillingManage: "billing.manage",
  /** Who is in a customer, and who is a guest in a project. */
  PeopleRead: "people.read",
  PeopleManage: "people.manage",
  SettingsRead: "settings.read",
  SettingsManage: "settings.manage",
  RecoveryKit: "recovery.kit",
  /** Asking a language model (ADR-0042). */
  AiUse: "ai.use",
  /** What customers have asked, and answering them (ADR-0054). */
  SupportRead: "support.read",
  SupportAnswer: "support.answer",
  AnswersManage: "answers.manage",
  /** Programs of others and their keys (ADR-0057): a customer's owners for their own. */
  ProgramsManage: "programs.manage",
} as const;

export type PermissionName = (typeof Permission)[keyof typeof Permission];

/** The signed-in user, their role and permissions. */
export function useCurrentUser() {
  return useQuery(AuthService.method.getCurrentUser);
}

/** Whether somebody works for the host. Customers and guests do not (ADR-0034). */
export function isStaff(me: GetCurrentUserResponse | undefined): boolean {
  return !!me?.role;
}

/**
 * Whether a customer has something to look after in the console: a reseller does, and whoever was one and sold
 * here still has the books, which their owners read.
 */
export const resells = (c: GetCurrentUserResponse["customers"][number]) =>
  c.reseller || (c.firmId !== "" && c.resellerPermissions.length > 0);

/**
 * Where somebody starts: staff in the console, and a reseller's people with what is theirs of it
 * (ADR-0068). Everybody else is in the panel, and so is whoever looks as a customer.
 */
export function homeOf(me: GetCurrentUserResponse | undefined) {
  const reseller = !me?.look && me?.customers.some(resells);
  return isStaff(me) || reseller ? "/console" : "/panel";
}

/** The customers in which somebody's role grants permission. */
export function customersWith(me: GetCurrentUserResponse | undefined, permission: PermissionName) {
  return (me?.customers ?? []).filter((c) => c.permissions.includes(permission));
}

/** Whether the signed-in user's role on the staff grants permission. */
export function can(me: GetCurrentUserResponse | undefined, permission: PermissionName): boolean {
  return me?.permissions.includes(permission) ?? false;
}
