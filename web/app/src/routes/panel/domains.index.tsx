// SPDX-License-Identifier: AGPL-3.0-only

import { Notice, PageHead } from "@innkeeper/ui";
import { createFileRoute, Link } from "@tanstack/react-router";
import { OwnDomains } from "../../components/domains/OwnDomains.tsx";
import { customersWith, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/panel/domains/")({ component: DomainsPage });

/** The domains of whoever is signed in. */
function DomainsPage() {
  const me = useCurrentUser().data;
  const customers = customersWith(me, Permission.BillingRead);
  return (
    <div className="flex flex-col gap-6">
      <PageHead title="Registered domains">
        All domains that you have through us, whichever project they lead to. The page of each has
        the rest. The records of all of them are on{" "}
        <Link to="/panel/dns" className="underline underline-offset-4">
          a page of its own
        </Link>
        .
      </PageHead>
      {me && customers.length === 0 && (
        <Notice tone="warning">Your role does not include domains.</Notice>
      )}
      {customers.map((c) => (
        <OwnDomains
          key={c.customerId}
          customerId={c.customerId}
          title={customers.length === 1 ? "Your domains" : c.name}
          canManage={c.permissions.includes(Permission.BillingManage)}
        />
      ))}
    </div>
  );
}
