// SPDX-License-Identifier: AGPL-3.0-only

import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { type ProjectSection, projectSections, sectionParams } from "../../lib/projects.ts";

/** The sections of a project's page. On a phone, the row scrolls by itself. */
export function ProjectNav({
  projectId,
  name,
  current,
}: {
  projectId: string;
  name: string;
  current: ProjectSection | undefined;
}) {
  return (
    <nav aria-label={`Sections of ${name}`} className="overflow-x-auto border-b border-line">
      <ul className="flex gap-1">
        {projectSections.map((s) => (
          <li key={s.id}>
            <Link
              to="/panel/projects/$projectId/{-$section}"
              params={sectionParams(projectId, s.id)}
              aria-current={s.id === current ? "page" : undefined}
              className={`-mb-px block whitespace-nowrap border-b-2 px-3 py-2 text-sm font-medium focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus ${
                s.id === current
                  ? "border-primary text-fg"
                  : "border-transparent text-fg-muted hover:border-line-strong hover:text-fg"
              }`}
            >
              {s.label}
            </Link>
          </li>
        ))}
      </ul>
    </nav>
  );
}

/** A link to a section of a project's page. */
export function SectionLink({
  projectId,
  section,
  className = "underline underline-offset-4",
  children,
}: {
  projectId: string;
  section: ProjectSection;
  className?: string;
  children: ReactNode;
}) {
  return (
    <Link
      to="/panel/projects/$projectId/{-$section}"
      params={sectionParams(projectId, section)}
      className={className}
    >
      {children}
    </Link>
  );
}
