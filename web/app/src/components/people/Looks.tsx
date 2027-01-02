// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import { useQuery } from "@connectrpc/connect-query";
import { type Look, PeopleService } from "@innkeeper/api";
import { Card, Notice } from "@innkeeper/ui";
import { errorMessage } from "../../lib/errors.ts";
import { clockTime } from "../../lib/glance.ts";
import { dayIn } from "../../lib/people.ts";

/** Who of the staff looked at a customer's panel, and why (ADR-0034, decision 18). */
export function Looks({
  customerId,
  title,
  intro,
}: {
  customerId: string;
  title: string;
  intro: string;
}) {
  const { data, error } = useQuery(PeopleService.method.listLooks, { customerId });
  return (
    <Card title={title}>
      <div className="flex flex-col gap-3 text-sm">
        <p className="text-fg-muted">{intro}</p>
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {data &&
          (data.looks.length === 0 ? (
            <p>Nobody did in the last 90 days.</p>
          ) : (
            <ul aria-label={title} className="divide-y divide-line border-t border-line">
              {data.looks.map((l) => (
                <li key={l.id} className="py-3 last:pb-0">
                  <p className="font-medium [overflow-wrap:anywhere]">
                    {l.name}
                    {l.beganAt && `, on ${dayIn(timestampDate(l.beganAt))}`}
                  </p>
                  <p className="text-fg-muted [overflow-wrap:anywhere]">
                    {fromTo(l)}. {l.reason}
                  </p>
                </li>
              ))}
            </ul>
          ))}
      </div>
    </Card>
  );
}

const fromTo = (l: Look) =>
  [l.beganAt, l.endsAt]
    .filter((at) => at !== undefined)
    .map((at, n) => `${n === 0 ? "From" : "to"} ${clockTime(timestampDate(at))}`)
    .join(" ");
