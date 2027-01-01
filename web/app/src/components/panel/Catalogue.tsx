// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type CatalogApp, CatalogService } from "@innkeeper/api";
import { buttonClasses, Notice, textLink } from "@innkeeper/ui";
import { describeNeeds } from "../../lib/catalogue.ts";
import { errorMessage } from "../../lib/errors.ts";
import { SectionLink } from "./ProjectNav.tsx";

/** The apps of the catalogue: what Innkeeper sets up in a project by itself (ADR-0027). */
export function useCatalogue(projectId: string) {
  return useQuery(
    CatalogService.method.listCatalogApps,
    { projectId },
    { staleTime: 60_000, refetchOnWindowFocus: false },
  );
}

/** Each leads to the page on which a site is added: it gets one, with HTTPS and passwords of its own. */
export function Catalogue({ projectId }: { projectId: string }) {
  const { data, error, isPending } = useCatalogue(projectId);
  return (
    <div className="flex flex-col gap-3">
      <p className="text-fg-muted">
        We set these up for you, each with a website, HTTPS and passwords of its own.
      </p>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && (
        <ul aria-label="Our list" className="divide-y divide-line border-t border-line">
          {data.apps.map((a) => (
            <CatalogueItem key={a.id} app={a} projectId={projectId} />
          ))}
        </ul>
      )}
    </div>
  );
}

function CatalogueItem({ app, projectId }: { app: CatalogApp; projectId: string }) {
  return (
    <li className="flex flex-wrap items-center gap-x-4 gap-y-2 py-3">
      <div className="min-w-0 flex-[1_1_14rem]">
        <h3 className="font-semibold">{app.name}</h3>
        <p>{app.summary}</p>
        <p className="text-xs text-fg-muted">
          {describeNeeds(app)}.{" "}
          <a href={app.website} target="_blank" rel="noreferrer" className={textLink}>
            {app.name}'s website
          </a>
          , {app.licence} licence.
        </p>
      </div>
      <SectionLink
        projectId={projectId}
        section="new-site"
        item={app.id}
        className={buttonClasses()}
      >
        Install <span className="sr-only">{app.name}</span>
      </SectionLink>
    </li>
  );
}
