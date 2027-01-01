// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type CatalogApp, CatalogService } from "@innkeeper/api";
import { buttonClasses, Card, Notice } from "@innkeeper/ui";
import { describeNeeds } from "../../lib/catalogue.ts";
import { errorMessage } from "../../lib/errors.ts";
import { SectionLink } from "./ProjectNav.tsx";

/**
 * The app catalogue (ADR-0027): apps that Innkeeper sets up in a project, with a site and passwords of their own.
 * Each leads to the page on which a site is added.
 */
export function CatalogueCard({ projectId, canManage }: { projectId: string; canManage: boolean }) {
  const { data, error, isPending } = useQuery(
    CatalogService.method.listCatalogApps,
    { projectId },
    { staleTime: 60_000, refetchOnWindowFocus: false },
  );
  return (
    <Card title="App catalogue">
      <div className="flex flex-col gap-4">
        <p className="text-sm text-fg-muted">
          We set these apps up for you, with HTTPS and passwords of their own. Each gets a site,
          under{" "}
          <SectionLink projectId={projectId} section="sites">
            Sites
          </SectionLink>
          . Those that run in containers are among the container apps too.
        </p>
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && (
          <ul aria-label="App catalogue" className="grid gap-3 sm:grid-cols-2">
            {data.apps.map((a) => (
              <CatalogueItem key={a.id} app={a} projectId={projectId} canManage={canManage} />
            ))}
          </ul>
        )}
      </div>
    </Card>
  );
}

function CatalogueItem({
  app,
  projectId,
  canManage,
}: {
  app: CatalogApp;
  projectId: string;
  canManage: boolean;
}) {
  return (
    <li className="flex flex-col gap-2 rounded-lg border border-line p-3 text-sm">
      <h3 className="text-base font-medium">{app.name}</h3>
      <p>{app.summary}</p>
      <p className="text-xs text-fg-muted">
        {describeNeeds(app)}.{" "}
        <a
          href={app.website}
          target="_blank"
          rel="noreferrer"
          className="underline underline-offset-4"
        >
          {app.name}'s website
        </a>
        , {app.licence} licence.
      </p>
      {canManage && (
        <div className="mt-auto pt-1">
          <SectionLink
            projectId={projectId}
            section="new-site"
            item={app.id}
            className={buttonClasses()}
          >
            Install <span className="sr-only">{app.name}</span>
          </SectionLink>
        </div>
      )}
    </li>
  );
}
