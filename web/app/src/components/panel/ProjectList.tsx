// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Account, HostingService } from "@innkeeper/api";
import { Badge, Card, EmptyState, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { FolderOpen } from "lucide-react";
import { errorMessage } from "../../lib/errors.ts";
import { describeLimits, describeState, refreshInterval } from "../../lib/hosting.ts";
import { isStaff, useCurrentUser } from "../../lib/session.ts";

/** The projects that the user can see, under the customers that have them if there are several. */
export function ProjectList() {
  const staff = isStaff(useCurrentUser().data);
  const { data, error, isPending } = useQuery(
    HostingService.method.listAccounts,
    {},
    { refetchInterval: (query) => refreshInterval(query.state.data?.accounts ?? []) },
  );
  const groups = byCustomer(data?.accounts ?? []);
  const [only] = groups;
  if (error || isPending || !only) {
    return (
      <Card title="Your projects">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && (
          <EmptyState icon={<FolderOpen size={28} />} title="No projects yet">
            A project holds a site or an app, or a few that belong together.
            {!staff && " Your host makes them for you, or gives you places to make them yourself."}
          </EmptyState>
        )}
      </Card>
    );
  }
  if (groups.length === 1) {
    return (
      <Card title="Your projects">
        <Projects label="Projects" projects={only.projects} />
      </Card>
    );
  }
  return groups.map((g) => (
    <Card key={g.id} title={g.name || (staff ? "Your own projects" : "Other projects")}>
      <Projects label={g.name ? `Projects of ${g.name}` : "Projects"} projects={g.projects} />
    </Card>
  ));
}

/** The projects by their customers: the host's own first, then by name. */
export function byCustomer(accounts: Account[]) {
  const groups = new Map<string, { id: string; name: string; projects: Account[] }>();
  for (const a of accounts) {
    const group = groups.get(a.customerId) ?? {
      id: a.customerId,
      name: a.customerName,
      projects: [],
    };
    group.projects.push(a);
    groups.set(a.customerId, group);
  }
  return [...groups.values()].sort((a, b) => a.name.localeCompare(b.name));
}

function Projects({ label, projects }: { label: string; projects: Account[] }) {
  return (
    <ul aria-label={label} className="divide-y divide-line">
      {projects.map((p) => {
        const { label, tone } = describeState(p.state);
        return (
          <li key={p.id} className="flex flex-wrap items-center justify-between gap-3 py-3">
            <div className="min-w-0">
              <Link
                to="/panel/projects/$projectId/{-$section}/{-$item}/{-$part}"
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
  );
}
