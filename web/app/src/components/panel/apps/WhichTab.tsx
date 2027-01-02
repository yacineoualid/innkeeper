// SPDX-License-Identifier: AGPL-3.0-only

import { isStaff, useCurrentUser } from "../../../lib/session.ts";
import { SectionRow, sectionClasses } from "../../SectionRow.tsx";
import { SectionLink } from "../ProjectNav.tsx";

/** Apps and databases are one entry of a customer's menu. The staff have both above the page. */
export function WhichTab({
  projectId,
  current,
}: {
  projectId: string;
  current: "apps" | "databases";
}) {
  if (isStaff(useCurrentUser().data)) return null;
  const tab = (section: "apps" | "databases", label: string) => (
    <li>
      <SectionLink
        projectId={projectId}
        section={section}
        className={sectionClasses(section === current)}
      >
        {label}
      </SectionLink>
    </li>
  );
  return (
    <SectionRow label="Sections of Apps and databases" current={current}>
      {tab("apps", "Apps")}
      {tab("databases", "Databases")}
    </SectionRow>
  );
}
