// SPDX-License-Identifier: AGPL-3.0-only

import { Notice } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import { Fragment } from "react";
import { Looks } from "../../components/people/Looks.tsx";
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
          there: let them in on the project's page, under Files, Other ways in.
        </p>
      </div>
      {me && customers.length === 0 && (
        <Notice tone="warning">Your role does not include people.</Notice>
      )}
      {customers.map((c) => {
        const manages = c.permissions.includes(Permission.PeopleManage);
        const only = customers.length === 1;
        return (
          <Fragment key={c.customerId}>
            <People
              place={{ customerId: c.customerId }}
              title={only ? "People" : c.name}
              intro={`They have a role in ${c.name}, and in all of its projects.`}
              nobody="Nobody is here yet."
              canManage={manages}
              myId={me?.user?.id}
            />
            {manages && (
              <Looks
                customerId={c.customerId}
                title={only ? "When your host looked" : `When your host looked at ${c.name}`}
                intro="Your host's staff can see the panel as you do, for a reason that they give here. They change nothing meanwhile, and see no files, secrets and terminals."
              />
            )}
          </Fragment>
        );
      })}
    </div>
  );
}
