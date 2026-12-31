// SPDX-License-Identifier: AGPL-3.0-only

import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { type ProjectSection, projectSections, sectionParams } from "../../lib/projects.ts";
import { SectionRow, sectionClasses } from "../SectionRow.tsx";

/** The sections of a project's page. */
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
    <SectionRow label={`Sections of ${name}`} current={current}>
      {projectSections
        .filter((s) => !("quiet" in s) || s.id === current)
        .map((s) => (
          <li key={s.id}>
            <Link
              to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
              params={sectionParams(projectId, s.id)}
              activeOptions={{ exact: true }}
              aria-current={s.id === current ? "page" : undefined}
              className={sectionClasses(s.id === current)}
            >
              {s.label}
            </Link>
          </li>
        ))}
    </SectionRow>
  );
}

/** A link to a section of a project's page. */
export function SectionLink({
  projectId,
  section,
  item,
  className = "underline underline-offset-4",
  children,
}: {
  projectId: string;
  section: ProjectSection;
  /** What of it, such as a site by its name. */
  item?: string;
  className?: string;
  children: ReactNode;
}) {
  return (
    <Link
      to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
      params={{ ...sectionParams(projectId, section), item }}
      className={className}
    >
      {children}
    </Link>
  );
}
