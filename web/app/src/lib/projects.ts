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
  // Only for a project that is empty, or was filled so: the overview leads there.
  { id: "bring", label: "Bring your site", quiet: true },
] as const satisfies { id: string; label: string; quiet?: boolean }[];

export type ProjectSection = (typeof projectSections)[number]["id"];

/** The section that an address names: the overview without one, undefined for an unknown one. */
export function projectSection(part: string | undefined): ProjectSection | undefined {
  if (!part) return "overview";
  return projectSections.find((s) => s.id === part)?.id;
}

/** The router's parameters for a section's address; the overview's has no last part. */
export function sectionParams(projectId: string, section: ProjectSection) {
  return { projectId, section: section === "overview" ? undefined : section };
}
