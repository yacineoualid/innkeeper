// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { People } from "../../components/people/People.tsx";
import { customersWith, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/panel/people")({ component: PeoplePage });

/** Who else may touch a customer's projects. */
function PeoplePage() {
  const me = useCurrentUser().data;
  const customers = customersWith(me, Permission.PeopleRead);
  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold">People</h1>
        <p className="text-fg-muted">
          Who can see and change your projects. Somebody who should see one project only is a guest
          there: let them in on the project's page, under Files and access.
        </p>
      </div>
      {me && customers.length === 0 && (
        <Notice tone="warning">Your role does not include people.</Notice>
      )}
      {customers.map((c) => (
        <People
          key={c.customerId}
          place={{ customerId: c.customerId }}
          title={customers.length > 1 ? c.name : "People"}
          intro={`They have a role in ${c.name}, and in all of its projects.`}
          nobody="Nobody is here yet."
          canManage={c.permissions.includes(Permission.PeopleManage)}
          myId={me?.user?.id}
        />
      ))}
    </div>
  );
}
