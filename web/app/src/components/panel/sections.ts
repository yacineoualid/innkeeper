// SPDX-License-Identifier: AGPL-3.0-only

import { lazyRouteComponent } from "@tanstack/react-router";

/**
 * The sections of a project besides its first page. The program of each comes when somebody opens it, or is
 * about to: whoever looks after a website need not load what runs a terminal.
 */
export const Sites = lazyRouteComponent(() => import("./Sites.tsx"), "Sites");
export const SitePage = lazyRouteComponent(() => import("./first/SitePage.tsx"), "SitePage");
export const AddSite = lazyRouteComponent(() => import("./add/AddSite.tsx"), "AddSite");
export const LatelyPage = lazyRouteComponent(() => import("./first/Lately.tsx"), "LatelyPage");
export const PlanAndUse = lazyRouteComponent(() => import("./PlanAndUse.tsx"), "PlanAndUse");
export const Domains = lazyRouteComponent(() => import("./Domains.tsx"), "Domains");
export const Email = lazyRouteComponent(() => import("./Email.tsx"), "Email");
export const AppsSection = lazyRouteComponent(() => import("./AppsSection.tsx"), "AppsSection");
export const Databases = lazyRouteComponent(() => import("./Databases.tsx"), "Databases");
export const FilesSection = lazyRouteComponent(() => import("./FilesSection.tsx"), "FilesSection");
export const Backups = lazyRouteComponent(() => import("./Backups.tsx"), "Backups");
export const BringPage = lazyRouteComponent(() => import("./Bring.tsx"), "BringPage");
export const SecuritySection = lazyRouteComponent(
  () => import("./SecuritySection.tsx"),
  "SecuritySection",
);

const programs: Record<string, { preload?: () => Promise<void> | undefined }> = {
  sites: Sites,
  "new-site": AddSite,
  lately: LatelyPage,
  use: PlanAndUse,
  domains: Domains,
  email: Email,
  apps: AppsSection,
  databases: Databases,
  files: FilesSection,
  backups: Backups,
  bring: BringPage,
  security: SecuritySection,
};

/** Has the program of a section come before somebody is there, such as when they point at its link. */
export function loadSection(section?: string, item?: string) {
  const program = section === "sites" && item ? SitePage : programs[section ?? ""];
  // If it does not come, the page itself says so once it is open.
  program?.preload?.()?.catch(() => {});
}
