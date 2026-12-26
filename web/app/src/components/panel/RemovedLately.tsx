// SPDX-License-Identifier: AGPL-3.0-only

import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { Button, Notice } from "@innkeeper/ui";
import { useId, useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";

export interface Removed {
  id: string;
  name: string;
  removedAt?: Timestamp | undefined;
  /** What it had, such as "3 records". */
  had: string;
}

/** What somebody removed in the last 30 days and can put back (ADR-0043). */
export function RemovedLately({
  removed,
  onPutBack,
}: {
  removed: Removed[];
  /** Puts one back; its error is shown here. */
  onPutBack: (id: string) => Promise<void>;
}) {
  const heading = useId();
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();
  async function back(id: string) {
    setBusy(id);
    setError(undefined);
    try {
      await onPutBack(id);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }
  if (removed.length === 0) return null;
  return (
    <section aria-labelledby={heading} className="flex flex-col gap-2 border-t border-line pt-4">
      <h3 id={heading} className="font-medium">
        Removed in the last 30 days
      </h3>
      {error && <Notice tone="danger">{error}</Notice>}
      <ul aria-labelledby={heading} className="divide-y divide-line text-sm">
        {removed.map((r) => (
          <li key={r.id} className="flex flex-wrap items-center justify-between gap-3 py-2">
            <span className="min-w-48 flex-1 break-words">
              {r.name}
              <span className="text-fg-muted">
                {" · "}
                {r.had}
                {r.removedAt && `, removed on ${formatTime(r.removedAt)}`}
              </span>
            </span>
            <Button
              aria-label={`Put ${r.name} back`}
              busy={busy === r.id}
              disabled={busy !== undefined}
              onClick={() => void back(r.id)}
            >
              Put back
            </Button>
          </li>
        ))}
      </ul>
    </section>
  );
}
