// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { HostingService } from "@innkeeper/api";
import { Badge, Card, EmptyState, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { FolderOpen } from "lucide-react";
import { errorMessage } from "../../lib/errors.ts";
import { describeLimits, describeState, refreshInterval } from "../../lib/hosting.ts";

/** The projects the user can see: on a personal server, its hosting accounts (D1). */
export function ProjectList() {
  const { data, error, isPending } = useQuery(
    HostingService.method.listAccounts,
    {},
    { refetchInterval: (query) => refreshInterval(query.state.data?.accounts ?? []) },
  );
  const projects = data?.accounts ?? [];
  return (
    <Card title="Your projects">
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && projects.length === 0 && (
        <EmptyState icon={<FolderOpen size={28} />} title="No projects yet">
          A project holds a site or an app, or a few that belong together.
        </EmptyState>
      )}
      {projects.length > 0 && (
        <ul aria-label="Projects" className="divide-y divide-line">
          {projects.map((p) => {
            const { label, tone } = describeState(p.state);
            return (
              <li key={p.id} className="flex flex-wrap items-center justify-between gap-3 py-3">
                <div className="min-w-0">
                  <Link
                    to="/panel/projects/$projectId/{-$section}"
                    params={{ projectId: p.id }}
                    className="font-medium underline-offset-4 hover:underline"
                  >
                    {p.name}
                  </Link>
                  <p className="text-xs text-fg-muted">
                    {[p.nodeName, describeLimits(p.limits)].filter(Boolean).join(" · ")}
                  </p>
                </div>
                <Badge tone={tone}>{label}</Badge>
              </li>
            );
          })}
        </ul>
      )}
    </Card>
  );
}
