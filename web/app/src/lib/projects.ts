// SPDX-License-Identifier: AGPL-3.0-only

/**
 * The sections of a project's page (ADR-0030, decision 7), by the last part of
 * their address. Bookmarks, emails and the guides lead to them: do not rename.
 */
export const projectSections = [
  { id: "overview", label: "Overview" },
  { id: "sites", label: "Sites" },
  { id: "domains", label: "Domains" },
  { id: "email", label: "Email" },
  { id: "apps", label: "Apps" },
  { id: "databases", label: "Databases" },
  { id: "files", label: "Files and access" },
  { id: "backups", label: "Backups" },
  { id: "security", label: "Security" },
  // The first page leads there.
  { id: "use", label: "Plan and use", quiet: true },
  { id: "lately", label: "What happened lately", quiet: true },
  // The page with two questions. An app of the catalogue may stand behind it.
  { id: "new-site", label: "Add a site", quiet: true },
  // Only for a project that is empty, or was filled so: the overview leads there.
  { id: "bring", label: "Bring your site", quiet: true },
] as const satisfies { id: string; label: string; quiet?: boolean }[];

export type ProjectSection = (typeof projectSections)[number]["id"];

/** The section that an address names: the overview without one, undefined for an unknown one. */
export function projectSection(part: string | undefined): ProjectSection | undefined {
  if (!part) return "overview";
  return projectSections.find((s) => s.id === part)?.id;
}

/** The address of a project's page, for the router. */
export const projectPath = "/panel/projects/$projectId/{-$section}/{-$item}/{-$part}" as const;

/** The router's parameters for a section's address; the overview's has no last part. */
export function sectionParams(projectId: string, section: ProjectSection) {
  // The router keeps what is not said, such as the site that is open.
  return {
    projectId,
    section: section === "overview" ? undefined : section,
    item: undefined,
    part: undefined,
  };
}

/** The parts of a site's page that are pages of their own, by the last part of their address. */
export const siteParts = [
  { id: "address", label: "Address" },
  { id: "runs", label: "What it runs" },
  { id: "visitors", label: "Who may come in" },
  { id: "redirects", label: "Where old addresses lead" },
  { id: "filter", label: "Filter for attacks" },
  { id: "answers", label: "Pages for errors, and headers" },
  { id: "apps", label: "Parts that an app answers" },
  { id: "care", label: "Who looks after it" },
  { id: "speed", label: "Fast pages" },
  { id: "requests", label: "Requests" },
  { id: "logs", label: "Logs" },
] as const satisfies { id: string; label: string }[];

export type SitePart = (typeof siteParts)[number]["id"];

/** The router's parameters for a site's page, or for one of its parts. */
export function siteParams(site: { projectId: string; name: string }, part?: SitePart) {
  return { projectId: site.projectId, section: "sites", item: site.name, part };
}
