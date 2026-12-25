// SPDX-License-Identifier: AGPL-3.0-only

import { Button, Notice } from "@innkeeper/ui";
import { errorMessage } from "../../lib/errors.ts";
import { besideOthers } from "../../lib/sites.ts";

/**
 * Why a site or a domain was refused. If that is for the domain of somebody
 * else beside it, staff can allow it (ADR-0034, decision 14).
 */
export function DomainRefused({
  error,
  busy,
  onAllow,
}: {
  error: unknown;
  busy: boolean;
  onAllow: () => void;
}) {
  if (!error) return null;
  const beside = besideOthers(error);
  if (!beside) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  return (
    <Notice tone="warning">
      <div className="flex flex-col gap-3">
        <p>
          {errorMessage(error)}
          {beside.project &&
            ` It is in the project ${beside.project}${beside.customer ? `, of ${beside.customer}` : ""}.`}{" "}
          Only add {beside.domain} if both belong together, or if whoever has the other knows of it:
          with a wildcard in its DNS, visitors who look for one come to the other.
        </p>
        <div>
          <Button busy={busy} onClick={onAllow}>
            Add {beside.domain} all the same
          </Button>
        </div>
      </div>
    </Notice>
  );
}
