// SPDX-License-Identifier: AGPL-3.0-only

import type { Account } from "@innkeeper/api";
import { ProjectAdviceCard } from "../advice/AdviceList.tsx";
import { FileCheckCard } from "./FileCheck.tsx";

/** What could be better about a project, and files that look harmful. */
export function SecuritySection({ project, canManage }: { project: Account; canManage: boolean }) {
  const props = { projectId: project.id, canManage };
  return (
    <>
      <ProjectAdviceCard {...props} />
      <FileCheckCard {...props} projectName={project.name} />
    </>
  );
}
