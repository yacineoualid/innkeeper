// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { ResellerService } from "@innkeeper/api";
import { Badge, Card, EmptyState, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { Store } from "lucide-react";
import { errorMessage } from "../../lib/errors.ts";
import { formatDate } from "../../lib/format.ts";
import { howMany } from "../../lib/resellers.ts";
import { Numbers } from "./Numbers.tsx";

/** The resellers, with what they have of what they may have, for the staff (ADR-0068). */
export function Resellers() {
  const { data, error, isPending } = useQuery(ResellerService.method.listResellers);
  return (
    <Card title="Who they are">
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data?.resellers.length === 0 && (
        <EmptyState icon={<Store size={28} />} title="No resellers yet">
          Make a plan for resellers below, and then a customer a reseller, on the customer’s page.
        </EmptyState>
      )}
      {data && data.resellers.length > 0 && (
        <ul aria-label="Resellers" className="divide-y divide-line">
          {data.resellers.map((r) => (
            <li
              key={r.id}
              className="flex flex-wrap items-start justify-between gap-x-8 gap-y-3 py-3"
            >
              <div className="min-w-0">
                <Link
                  to="/console/customers/$customerId"
                  params={{ customerId: r.id }}
                  className="font-medium break-words underline-offset-4 hover:underline"
                >
                  {r.name}
                </Link>
                <p className="text-xs text-fg-muted">
                  {r.plan ? `Plan ${r.plan.name}` : "No plan yet"}
                  {r.since && ` · since ${formatDate(r.since)}`}
                </p>
                {(r.stops.length > 0 || r.suspended > 0) && (
                  <div className="mt-2 flex flex-wrap gap-2">
                    {r.stops.length > 0 && <Badge tone="warning">Stopped</Badge>}
                    {r.suspended > 0 && (
                      <Badge tone="danger">
                        {howMany(r.suspended, "project", "projects")} below suspended
                      </Badge>
                    )}
                  </div>
                )}
              </div>
              <div className="text-sm">
                <Numbers reseller={r} />
              </div>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}
