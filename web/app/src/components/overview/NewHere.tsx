// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { CustomerService, FindService } from "@innkeeper/api";
import { Card, Door, Thing, Things, textLink, thingLink } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { hasWhat, rowsOf, sinceWhen, sorted } from "../../lib/customers.ts";
import { Permission } from "../../lib/session.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import { useSide } from "../../lib/side.tsx";

const few = 4;

/** Who came last, and what they have. */
export function NewHere() {
  const { resellerId, can } = useSide();
  const has = useInstallation().data?.features.includes(Feature.Customers) ?? false;
  const enabled = has && can(Permission.CustomersRead);
  const all = useQuery(CustomerService.method.listCustomers, { resellerId }, { enabled }).data;
  const glances = useQuery(
    FindService.method.glanceAtCustomers,
    { resellerId },
    { enabled, retry: false },
  ).data;
  if (!enabled || !all) return null;
  const rows = sorted(rowsOf(all.customers, glances?.customers), "since").slice(0, few);
  return (
    <section aria-labelledby="new-here" className="flex flex-col gap-2.5">
      <div className="flex items-baseline justify-between gap-3">
        <h2 id="new-here" className="text-lg font-semibold">
          New here
        </h2>
        <Link to="/console/customers" className={`text-sm ${textLink}`}>
          All customers
        </Link>
      </div>
      {rows.length === 0 && (
        <Card title="Nobody yet">
          <p className="text-fg-muted">Whoever orders, or whom you add, stands here.</p>
        </Card>
      )}
      {rows.length > 0 && (
        <Things label="New here">
          {rows.map(({ customer: c, glance }) => (
            <Thing
              key={c.id}
              icon={<Door name={c.name} quiet />}
              title={
                <Link
                  to="/console/customers/$customerId"
                  params={{ customerId: c.id }}
                  className={thingLink}
                >
                  {c.name}
                </Link>
              }
              actions={<span className="text-fg-muted">{sinceWhen(c.createdAt)}</span>}
            >
              {hasWhat(glance)}
            </Thing>
          ))}
        </Things>
      )}
    </section>
  );
}
