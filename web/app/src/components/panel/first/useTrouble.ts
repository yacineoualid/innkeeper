// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { useQuery } from "@connectrpc/connect-query";
import {
  AlertKind,
  BackupService,
  LatelyService,
  MonitorService,
  type Site,
  SiteService,
} from "@innkeeper/api";
import { lastBackup } from "../../../lib/glance.ts";

/**
 * What is wrong with a site that does not work: since when, what was done shortly before, and the last good copy from
 * before that. For its own people, and for whoever they ask.
 */
export function useTrouble(site: Site) {
  const alert = useQuery(
    MonitorService.method.listAlerts,
    { accountId: site.projectId },
    { retry: false },
  ).data?.alerts.find((a) => a.kind === AlertKind.SITE && a.siteId === site.id && !a.endedAt);
  const { data: why } = useQuery(
    SiteService.method.explainSite,
    { siteId: site.id },
    { retry: false },
  );
  const { data: backups } = useQuery(
    BackupService.method.listBackups,
    { accountId: site.projectId },
    { retry: false },
  );
  const since = alert?.beganAt ?? why?.since;
  const { data: before } = useQuery(
    LatelyService.method.listLately,
    { accountId: site.projectId, until: since, limit: 3 },
    { retry: false, enabled: !!since },
  );
  const began = since && timestampDate(since);
  return {
    began,
    problem: why?.problem ?? "",
    /** Such as "Internal Server Error", if it answers at all. */
    seenAs: /^it answered \d+ \((.+)\)$/.exec(why?.problem ?? "")?.[1],
    // What was done long before is no guess at the reason.
    shortly: (before?.happenings ?? []).filter(
      (h) => h.at && began && began.getTime() - timestampDate(h.at).getTime() < 2 * 3_600_000,
    ),
    backups: backups?.backups ?? [],
    // The last one from before that. One from after it has what is broken in it, too.
    good: lastBackup(
      (backups?.backups ?? []).filter(
        (b) => b.startedAt && began && timestampDate(b.startedAt) < began,
      ),
    ),
  };
}
