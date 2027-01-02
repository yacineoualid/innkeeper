// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { HostingService } from "@innkeeper/api";
import { Columns, Notice, PageHead } from "@innkeeper/ui";
import { createFileRoute } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { Looks } from "../../components/people/Looks.tsx";
import { People } from "../../components/people/People.tsx";
import { customersWith, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/panel/people")({ component: PeoplePage });

/** Who gets in at a customer, and in which of its projects guests are. */
export function PeoplePage() {
  const me = useCurrentUser().data;
  const customers = customersWith(me, Permission.PeopleRead);
  const projects = useQuery(HostingService.method.listAccounts, {}).data?.accounts ?? [];
  const only = customers.length === 1;
  const head = (action?: ReactNode) => (
    <PageHead title="People" actions={action}>
      Who gets in here, and what they may do.
    </PageHead>
  );
  return (
    <div className="flex flex-col gap-6">
      {!only && head()}
      {me && customers.length === 0 && (
        <Notice tone="warning">Your role does not include people.</Notice>
      )}
      {customers.map((c) => {
        const manages = c.permissions.includes(Permission.PeopleManage);
        return (
          <section
            key={c.customerId}
            aria-label={only ? "Who gets in" : c.name}
            className="flex flex-col gap-6"
          >
            <People
              place={{ customerId: c.customerId }}
              head={
                only
                  ? head
                  : (action) => (
                      <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
                        <h2 className="text-xl font-semibold [overflow-wrap:anywhere]">{c.name}</h2>
                        {action}
                      </div>
                    )
              }
              below={(list, back) =>
                manages ? (
                  <Columns
                    beside={
                      <>
                        <Looks
                          customerId={c.customerId}
                          title={
                            only ? "When your host looked" : `When your host looked at ${c.name}`
                          }
                          intro="Your host's staff can see the panel as you do, for a reason that they give here. They change nothing meanwhile, and see no files, secrets and terminals."
                        />
                        {back}
                      </>
                    }
                  >
                    {list}
                  </Columns>
                ) : (
                  list
                )
              }
              projects={projects.filter((p) => p.customerId === c.customerId)}
              nobody="Nobody is here yet."
              canManage={manages}
              myId={me?.user?.id}
            />
          </section>
        );
      })}
    </div>
  );
}
