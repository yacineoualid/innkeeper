// SPDX-License-Identifier: AGPL-3.0-only

import type { Reseller } from "@innkeeper/api";
import { Badge } from "@innkeeper/ui";
import { resellerNumbers } from "../../lib/resellers.ts";

/** What a reseller has of what they may have. */
export function Numbers({ reseller }: { reseller: Reseller }) {
  return (
    <dl className="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-1.5">
      {resellerNumbers(reseller).map(({ label, has, full }) => (
        <div key={label} className="contents">
          <dt className="text-fg-muted">{label}</dt>
          <dd className="flex flex-wrap items-center gap-2 tabular-nums">
            {has}
            {full && <Badge tone="warning">All of it</Badge>}
          </dd>
        </div>
      ))}
    </dl>
  );
}
