// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { PeopleService } from "@innkeeper/api";
import { Card, Notice } from "@innkeeper/ui";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";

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
      <div className="flex flex-col gap-4">
        <p className="text-sm text-fg-muted">{intro}</p>
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {data &&
          (data.looks.length === 0 ? (
            <p className="text-fg-muted">Nobody did in the last 90 days.</p>
          ) : (
            <ul aria-label={title} className="divide-y divide-line rounded-md border border-line">
              {data.looks.map((l) => (
                <li key={l.id} className="p-3">
                  <p className="font-medium break-words">{l.reason}</p>
                  <p className="text-xs text-fg-muted">
                    {l.name} · {formatTime(l.beganAt)} to {formatTime(l.endsAt)}
                  </p>
                </li>
              ))}
            </ul>
          ))}
      </div>
    </Card>
  );
}
