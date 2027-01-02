// SPDX-License-Identifier: AGPL-3.0-only

import type { Account } from "@innkeeper/api";
import { Permission, useCurrentUser } from "../../lib/session.ts";
import { People } from "../people/People.tsx";

/**
 * People who are let into a project of the host's own, such as whoever builds its theme (ADR-0034). Those of a
 * customer's project are in the list of everybody who gets in at the customer.
 */
export function Guests({ project }: { project: Account }) {
  const me = useCurrentUser().data;
  if (project.customerId || !project.permissions.includes(Permission.PeopleRead)) return null;
  return (
    <section aria-label="Guests in this project" className="flex flex-col gap-3">
      <People
        place={{ projectId: project.id }}
        head={(action) => (
          <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
            <div>
              <h2 className="text-lg font-semibold">Guests</h2>
              <p className="text-sm text-fg-muted">
                Somebody who should see this project and no other, such as whoever builds the theme.
              </p>
            </div>
            {action}
          </div>
        )}
        nobody="Nobody is a guest in this project."
        canManage={project.permissions.includes(Permission.PeopleManage)}
        myId={me?.user?.id}
      />
    </section>
  );
}
