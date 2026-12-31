// SPDX-License-Identifier: AGPL-3.0-only

import { createQueryOptions, useQuery, useTransport } from "@connectrpc/connect-query";
import { type Zone, ZoneService } from "@innkeeper/api";
import { Card, textLink } from "@innkeeper/ui";
import { useQueries } from "@tanstack/react-query";
import { formatDate } from "../../../lib/format.ts";
import { whatChanged } from "../../../lib/zoneWords.ts";

/** How many of the last versions are named. */
const shown = 3;

/** What somebody last changed among the records of a domain, with the way to all versions. */
export function ZoneLately({ zone: z, onSee }: { zone: Zone; onSee: (version?: number) => void }) {
  const transport = useTransport();
  const versions =
    useQuery(ZoneService.method.listZoneVersions, { zoneId: z.id }).data?.versions ?? [];
  // A version stays as it is, so each is read once. The one before the last is only to compare with.
  const records = useQueries({
    queries: versions.slice(0, shown + 1).map((v) => ({
      ...createQueryOptions(
        ZoneService.method.getZoneVersion,
        { zoneId: z.id, number: v.number },
        { transport },
      ),
      staleTime: Number.POSITIVE_INFINITY,
      retry: false,
    })),
  });
  if (versions.length === 0) return null;
  return (
    <Card
      title="Changed lately"
      actions={
        <button type="button" className={`text-sm ${textLink}`} onClick={() => onSee()}>
          {versions.length === 1 ? "The first version" : `All ${versions.length} versions`}
        </button>
      }
    >
      <ul aria-label="Changed lately" className="divide-y divide-line text-sm">
        {versions.slice(0, shown).map((v, i) => (
          <li
            key={v.number}
            className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-0.5 py-2.5 first:pt-0 last:pb-0"
          >
            <div className="min-w-0 flex-[1_1_10rem]">
              <p className="font-medium [overflow-wrap:anywhere]">
                {whatChanged(z.name, v, records[i]?.data?.records, records[i + 1]?.data?.records)}
              </p>
              <p className="text-fg-muted">
                {[v.createdAt && formatDate(v.createdAt), v.by && `by ${v.by}`]
                  .filter(Boolean)
                  .join(", ")}
              </p>
            </div>
            {v.number !== z.version && (
              <button
                type="button"
                aria-label={`Compare version ${v.number}`}
                className={textLink}
                onClick={() => onSee(v.number)}
              >
                Compare
              </button>
            )}
          </li>
        ))}
      </ul>
    </Card>
  );
}
