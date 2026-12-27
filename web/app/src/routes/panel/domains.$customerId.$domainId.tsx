// SPDX-License-Identifier: AGPL-3.0-only

import { createFileRoute, Link } from "@tanstack/react-router";
import { OwnDomainPage } from "../../components/domains/OwnDomainPage.tsx";
import { can, customersWith, isStaff, Permission, useCurrentUser } from "../../lib/session.ts";

export const Route = createFileRoute("/panel/domains/$customerId/$domainId")({ component: Domain });

const linkClasses = "text-sm text-fg-muted underline-offset-4 hover:underline";

/** One domain, for its owners. The staff come here from their list. */
function Domain() {
  const { customerId, domainId } = Route.useParams();
  const me = useCurrentUser().data;
  const staff = !!me && isStaff(me) && !me.look;
  const own = customersWith(me, Permission.BillingManage).some((c) => c.customerId === customerId);
  return (
    <div className="flex flex-col gap-4">
      <p>
        {staff ? (
          <Link
            to="/console/sales/{-$section}"
            params={{ section: "domains" }}
            className={linkClasses}
          >
            All domains
          </Link>
        ) : (
          <Link to="/panel/domains" className={linkClasses}>
            All your domains
          </Link>
        )}
      </p>
      <OwnDomainPage
        key={domainId}
        customerId={customerId}
        domainId={domainId}
        canManage={own || (staff && can(me, Permission.BillingManage))}
      />
    </div>
  );
}
