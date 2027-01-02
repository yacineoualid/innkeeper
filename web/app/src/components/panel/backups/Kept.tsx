// SPDX-License-Identifier: AGPL-3.0-only

import { type ListBackupsResponse, OldVersions } from "@innkeeper/api";
import { Card, Notice, Switch } from "@innkeeper/ui";
import { placeAdvice } from "../../../lib/backups.ts";
import { keptFor } from "../../../lib/copies.ts";
import { formatTime } from "../../../lib/format.ts";
import { formatBytes } from "../../../lib/nodes.ts";

/** For how long backups are kept and where, and whether there is one each night. */
export function Kept({
  data,
  staff,
  busy,
  onNightly,
}: {
  data: ListBackupsResponse;
  staff: boolean;
  busy: boolean;
  /** Nothing for those who may not change it. */
  onNightly?: (nightly: boolean) => void;
}) {
  const { place, keep } = data;
  if (!place) return null;
  const kept = keep ? keptFor(keep) : [];
  const [first, ...then] = kept;
  return (
    <Card title="How long we keep them">
      <div className="flex flex-col gap-4 text-sm">
        {kept.length > 0 && (
          <ul aria-label="How long they are kept" className="flex gap-2.5">
            {kept.map(({ n, what }) => (
              <li key={what} className="flex-1 rounded-md bg-track px-3 py-2">
                <span className="block text-xl font-semibold tabular-nums">{n}</span>{" "}
                <span>{what}</span>
              </li>
            ))}
          </ul>
        )}
        <p className="text-fg-muted">
          {first &&
            then.length > 0 &&
            `One of each night at first${then.map(({ what }) => `, then one of each ${what.replace(/s$/, "")}`).join("")}. `}
          They have the files, the databases, the mail, the data of apps, and how all of it is set.
          They are encrypted
          {place.sameDisk ? "" : ", and in another place than the project"}
          {place.name && (
            <>
              : <span className="font-mono text-xs break-all">{place.name}</span>
            </>
          )}
          .{data.storedBytes > 0n && ` They take ${formatBytes(data.storedBytes)} there.`}
        </p>
        {placeAdvice(place, staff && place.oldVersions !== OldVersions.UNSPECIFIED).map(
          (advice) => (
            <Notice key={advice} tone="warning">
              {advice}
            </Notice>
          ),
        )}
        {onNightly && (
          <div className="flex flex-col gap-1 border-t border-line pt-4">
            <Switch
              label="Back up every night"
              checked={data.nightly}
              disabled={busy}
              onChange={onNightly}
            />
            {data.nextAt && (
              <p className="text-fg-muted">The next one is due {formatTime(data.nextAt)}.</p>
            )}
          </div>
        )}
        {!data.nightly && <Notice tone="warning">Nightly backups are off for this project.</Notice>}
        <p className="text-fg-muted">
          While its files are copied, the project stands still for a second or two: visitors wait,
          and lose nothing.
        </p>
      </div>
    </Card>
  );
}
