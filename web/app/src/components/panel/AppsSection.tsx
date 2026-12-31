// SPDX-License-Identifier: AGPL-3.0-only

import type { Account } from "@innkeeper/api";
import { CatalogueCard } from "./Catalogue.tsx";
import { ContainerAppsCard } from "./ContainerApps.tsx";
import { ProcessesCard } from "./Processes.tsx";

/** What runs in a project besides its sites, and the catalogue. */
export function AppsSection({ project, canManage }: { project: Account; canManage: boolean }) {
  const props = { projectId: project.id, canManage };
  return (
    <>
      {canManage && <CatalogueCard {...props} />}
      <ProcessesCard {...props} />
      <ContainerAppsCard {...props} />
    </>
  );
}
