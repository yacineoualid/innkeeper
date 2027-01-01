// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useTransport } from "@connectrpc/connect-query";
import { SiteService } from "@innkeeper/api";
import { buttonClasses, Card, Notice, PageHead } from "@innkeeper/ui";
import { Plus } from "lucide-react";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { howSites } from "../../lib/glance.ts";
import { isStaff, useCurrentUser } from "../../lib/session.ts";
import { SiteCards } from "./first/SiteCards.tsx";
import { useSites } from "./first/useSites.ts";
import { SectionLink } from "./ProjectNav.tsx";
import { RemovedLately } from "./RemovedLately.tsx";

/** A project's sites, each of which leads to a page of its own, what was removed lately, and the way to another one. */
export function Sites({ projectId, canManage }: { projectId: string; canManage: boolean }) {
  const staff = isStaff(useCurrentUser().data);
  const { list, sites } = useSites(projectId);
  const transport = useTransport();
  // What did not come back with a site that was put back.
  const [leftOut, setLeftOut] = useState<string[]>([]);
  const add = canManage && (
    <SectionLink
      projectId={projectId}
      section="new-site"
      className={buttonClasses({ variant: "primary" })}
    >
      <Plus aria-hidden size={16} />
      Add a site
    </SectionLink>
  );
  return (
    <>
      {staff ? (
        add && <div className="flex justify-end">{add}</div>
      ) : (
        <PageHead title="Sites" actions={add}>
          {sites && howSites(sites.map((s) => s.is))}
        </PageHead>
      )}
      {list.error && <Notice tone="danger">{errorMessage(list.error)}</Notice>}
      {list.isPending && <p className="text-fg-muted">Loading…</p>}
      {sites && sites.length > 0 && <SiteCards sites={sites} canManage={canManage} />}
      {sites?.length === 0 && (
        <Card title="No sites yet">
          <p className="max-w-prose">
            A website, a shop, files of your own or an app: it takes two questions, and about a
            minute.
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
    </>
  );
}
