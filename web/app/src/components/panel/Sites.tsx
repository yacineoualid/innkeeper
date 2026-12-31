// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { SiteService } from "@innkeeper/api";
import { Card, Notice, PageHead } from "@innkeeper/ui";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { howSites } from "../../lib/glance.ts";
import { isStaff, useCurrentUser } from "../../lib/session.ts";
import { SiteCards } from "./first/SiteCards.tsx";
import { useSites } from "./first/useSites.ts";
import { NewSite } from "./NewSite.tsx";
import { RemovedLately } from "./RemovedLately.tsx";
import { useBackends, usePhpVersions } from "./SiteStack.tsx";

/** A project's sites, each of which leads to a page of its own, what was removed lately, and a form for another. */
export function Sites({ projectId, canManage }: { projectId: string; canManage: boolean }) {
  const staff = isStaff(useCurrentUser().data);
  const { list, sites } = useSites(projectId);
  const versions = usePhpVersions();
  const apps = useBackends(projectId);
  const transport = useTransport();
  // What did not come back with a site that was put back.
  const [leftOut, setLeftOut] = useState<string[]>([]);
  return (
    <>
      {!staff && <PageHead title="Sites">{sites && howSites(sites.map((s) => s.is))}</PageHead>}
      {list.error && <Notice tone="danger">{errorMessage(list.error)}</Notice>}
      {list.isPending && <p className="text-fg-muted">Loading…</p>}
      {sites && sites.length > 0 && <SiteCards sites={sites} canManage={canManage} />}
      {sites?.length === 0 && (
        <Card title="No sites yet">
          <p className="max-w-prose">
            A site serves files, PHP or one of the project's apps over HTTPS, on its domains. Apps
            from the catalogue make their own.
          </p>
        </Card>
      )}
      {leftOut.length > 0 && (
        <Notice tone="warning">The site is back, but not all of it. {leftOut.join(" ")}</Notice>
      )}
      {canManage && list.data && list.data.removed.length > 0 && (
        <div className="rounded-xl border border-line bg-surface p-5 sm:p-6 [&>section]:border-0 [&>section]:pt-0">
          <RemovedLately
            removed={list.data.removed.map((s) => ({
              ...s,
              had: s.domains.length > 0 ? s.domains.join(", ") : "no domain",
            }))}
            onPutBack={async (siteId) => {
              setLeftOut([]);
              const res = await createClient(SiteService, transport).putSiteBack({ siteId });
              setLeftOut(res.leftOut);
              await list.refetch();
            }}
          />
        </div>
      )}
      {canManage && (
        <Card title="New site">
          <NewSite projectId={projectId} versions={versions} apps={apps} onCreated={list.refetch} />
        </Card>
      )}
    </>
  );
}
