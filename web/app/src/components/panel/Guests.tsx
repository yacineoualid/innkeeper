// SPDX-License-Identifier: AGPL-3.0-only

import type { Account } from "@innkeeper/api";
import { Permission, useCurrentUser } from "../../lib/session.ts";
import { People } from "../people/People.tsx";

/**
 * People who are let into this project only, such as whoever builds the theme
 * (ADR-0034). Those who may touch all of a customer's projects are listed with
 * the customer.
 */
export function Guests({ project }: { project: Account }) {
  const me = useCurrentUser().data;
  if (!project.permissions.includes(Permission.PeopleRead)) return null;
  return (
    <People
      place={{ projectId: project.id }}
      title="Guests"
      intro={
        "Somebody who should see this project and no other, such as whoever builds the theme. " +
        "They sign in to the panel with a passkey of their own."
      }
      nobody="Nobody is a guest in this project."
      canManage={project.permissions.includes(Permission.PeopleManage)}
      myId={me?.user?.id}
    />
  );
}
