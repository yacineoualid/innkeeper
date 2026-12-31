// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { MonitorService, SiteService, TimeRange } from "@innkeeper/api";
import { siteStatus, viewsOf } from "../../../lib/glance.ts";
import { measuredEvery } from "../../../lib/monitor.ts";
import { siteRefreshInterval } from "../../../lib/sites.ts";
import type { SiteAtAGlance } from "./SiteCards.tsx";

/** A project's sites, with how each of them is and its page views. The pages about them ask for the same, once. */
export function useSites(projectId: string) {
  const list = useQuery(
    SiteService.method.listSites,
    { projectId },
    { refetchInterval: (query) => siteRefreshInterval(query.state.data?.sites ?? []) },
  );
  // How each answered its server last. Without it, a site is as its server made it.
  const traffic = useQuery(
    MonitorService.method.listSiteTraffic,
    { accountId: projectId, range: TimeRange.DAY },
    { refetchInterval: measuredEvery, retry: false },
  ).data?.sites;
  const views = useQuery(
    MonitorService.method.listPageViews,
    { accountId: projectId },
    { refetchInterval: 5 * measuredEvery, retry: false },
  ).data?.sites;
  const sites: SiteAtAGlance[] | undefined = list.data?.sites.map((site) => ({
    site,
    is: siteStatus(
      site,
      traffic?.find((t) => t.siteId === site.id),
    ),
    views: viewsOf(views, site.id),
  }));
  return { list, sites, traffic };
}
