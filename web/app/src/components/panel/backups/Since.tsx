// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { useInfiniteQuery } from "@connectrpc/connect-query";
import { type Backup, LatelyService } from "@innkeeper/api";
import { Card } from "@innkeeper/ui";
import { useEffect } from "react";
import { takenAt } from "../../../lib/copies.ts";
import { capital } from "../../../lib/format.ts";
import { clockTime, dayHeading } from "../../../lib/glance.ts";
import { whoDid } from "../first/Lately.tsx";
import { SectionLink } from "../ProjectNav.tsx";

/** How many are named, and in how many steps of a hundred they are looked for. */
const named = 6;
const most = 5;

/** What happened in a project after a backup was taken: all of that is not in it (ADR-0082). */
export function Since({ projectId, backup }: { projectId: string; backup: Backup }) {
  const begun = takenAt(backup);
  const { data, error, hasNextPage, isFetching, fetchNextPage } = useInfiniteQuery(
    LatelyService.method.listLately,
    { accountId: projectId, before: "", limit: 100 },
    {
      pageParamKey: "before",
      getNextPageParam: (page) => page.next || undefined,
      retry: false,
      staleTime: 60_000,
    },
  );
  const all = data?.pages.flatMap((p) => p.happenings) ?? [];
  const last = all.at(-1)?.at;
  const more =
    hasNextPage && !!last && timestampDate(last) > begun && (data?.pages.length ?? 0) < most;
  useEffect(() => {
    if (more && !isFetching) void fetchNextPage();
  }, [more, isFetching, fetchNextPage]);
  if (error) return null;
  const since = all.filter((h) => h.at && timestampDate(h.at) > begun);
  const left = since.length - named;
  return (
    <Card title="What happened since then">
      {!data || more ? (
        <p className="text-fg-muted">Loading…</p>
      ) : since.length === 0 ? (
        <p className="text-sm text-fg-muted">
          Nothing that anybody did here. What visitors did, such as orders, is not listed.
        </p>
      ) : (
        <div className="flex flex-col gap-3 text-sm">
          <p className="text-fg-muted">
            All of it would be gone from what you bring back, as would orders and comments.
          </p>
          <ul aria-label="What happened since then" className="divide-y divide-line">
            {since.slice(0, named).map((h) => {
              const at = h.at ? timestampDate(h.at) : begun;
              return (
                <li key={h.id} className="flex flex-wrap gap-x-4 gap-y-0.5 py-2.5 first:pt-0">
                  <span className="w-32 shrink-0 whitespace-nowrap text-fg-muted">
                    {dayHeading(at) === "Today" || dayHeading(at) === "Yesterday"
                      ? dayHeading(at)
                      : at.toLocaleDateString(undefined, { day: "numeric", month: "short" })}
                    , {clockTime(at)}
                  </span>{" "}
                  <span className="min-w-0 flex-[1_1_9rem] [overflow-wrap:anywhere]">
                    {capital(`${whoDid(h)} ${h.brief}`.trim())}
                  </span>
                </li>
              );
            })}
          </ul>
          {(left > 0 || hasNextPage) && (
            <p className="font-medium">
              <SectionLink projectId={projectId} section="lately">
                {left > 0 ? `And ${left.toLocaleString("en")} more` : "All that happened"}
              </SectionLink>
            </p>
          )}
        </div>
      )}
    </Card>
  );
}
