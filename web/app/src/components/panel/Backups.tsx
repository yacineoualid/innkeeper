// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import { type Backup, BackupService, type BackupPlace as Place } from "@innkeeper/api";
import { Badge, Button, Card, Notice, Switch } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import {
  backupKinds,
  backupSize,
  describeBackupState,
  goesOn,
  placeAdvice,
} from "../../lib/backups.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { formatBytes } from "../../lib/nodes.ts";

/** How many backups are shown until more are asked for. */
const few = 10;

/** A project's backups, and how it is backed up (ADR-0028). */
export function Backups({ projectId, canManage }: { projectId: string; canManage: boolean }) {
  const transport = useTransport();
  const { data, error, isPending, refetch } = useQuery(
    BackupService.method.listBackups,
    { accountId: projectId },
    { refetchInterval: (query) => (query.state.data?.backups.some(goesOn) ? 2_000 : 60_000) },
  );
  const [busy, setBusy] = useState<"start" | "nightly">();
  const [failure, setFailure] = useState<string>();
  const [all, setAll] = useState(false);

  async function act(what: "start" | "nightly", call: () => Promise<unknown>) {
    setBusy(what);
    setFailure(undefined);
    try {
      await call();
      await refetch();
    } catch (e) {
      setFailure(errorMessage(e));
    } finally {
      setBusy(undefined);
    }
  }

  const client = createClient(BackupService, transport);
  const place = data?.place;
  const backups = data?.backups ?? [];
  return (
    <Card title="Backups">
      <div className="flex flex-col gap-4">
        {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
        {isPending && <p className="text-fg-muted">Loading…</p>}
        {data && !place && (
          <Notice tone="warning">
            This project is not backed up: there is no place for backups yet. Choose one in{" "}
            <Link to="/console/settings" className="underline underline-offset-4">
              Settings
            </Link>
            .
          </Notice>
        )}
        {place && <PlaceNotes place={place} stored={data?.storedBytes ?? 0n} />}
        {data?.damage && (
          <Notice tone="danger">
            The backups may be damaged. {data.damage} A new backup stores again what is missing.
          </Notice>
        )}
        {place && canManage && (
          <div className="flex flex-wrap items-center justify-between gap-4">
            <Switch
              label="Back up every night"
              checked={data?.nightly ?? false}
              disabled={busy !== undefined}
              onChange={(nightly) =>
                void act("nightly", () =>
                  client.setNightlyBackups({ accountId: projectId, nightly }),
                )
              }
            />
            <Button
              busy={busy === "start"}
              disabled={busy !== undefined || backups.some(goesOn)}
              onClick={() => void act("start", () => client.startBackup({ accountId: projectId }))}
            >
              Back up now
            </Button>
          </div>
        )}
        {place && data?.nextAt && (
          <p className="text-sm text-fg-muted">The next one is due {formatTime(data.nextAt)}.</p>
        )}
        {place && data && !data.nightly && (
          <Notice tone="warning">Nightly backups are off for this project.</Notice>
        )}
        {failure && <Notice tone="danger">{failure}</Notice>}
        {place && backups.length === 0 && (
          <p className="text-sm text-fg-muted">There are no backups yet.</p>
        )}
        {backups.length > 0 && (
          <ul aria-label="Backups" className="divide-y divide-line">
            {(all ? backups : backups.slice(0, few)).map((b) => (
              <BackupItem key={b.id} backup={b} here={place?.name} />
            ))}
          </ul>
        )}
        {!all && backups.length > few && (
          <div>
            <Button onClick={() => setAll(true)}>Show all {backups.length}</Button>
          </div>
        )}
      </div>
    </Card>
  );
}

function PlaceNotes({ place, stored }: { place: Place; stored: bigint }) {
  return (
    <>
      <div className="flex flex-col gap-1 text-sm">
        <p>
          The project's files, its databases, the data of its container apps and its settings in
          Innkeeper are backed up, encrypted, to{" "}
          <span className="font-mono text-xs break-all">{place.name}</span>.
          {stored > 0n && ` Its backups take ${formatBytes(stored)} there.`}
        </p>
        <p className="text-fg-muted">
          While its files are copied, the project stands still, usually for a second or two:
          visitors wait and lose nothing. Putting backups back from this page comes with the next
          version.
        </p>
      </div>
      {placeAdvice(place).map((advice) => (
        <Notice key={advice} tone="warning">
          {advice}
        </Notice>
      ))}
    </>
  );
}

function BackupItem({ backup: b, here }: { backup: Backup; here?: string }) {
  const { label, tone } = describeBackupState(b.state);
  const size = backupSize(b);
  return (
    <li className="flex flex-col gap-1 py-3 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <span className="tabular-nums">{formatTime(b.startedAt ?? b.createdAt)}</span>
        <Badge tone={tone}>{label}</Badge>
        <span className="text-fg-muted">{backupKinds[b.kind]}</span>
      </div>
      {size && <p className="text-fg-muted">{size}</p>}
      {b.place && b.place !== here && (
        <p className="text-fg-muted">
          In an earlier place, <span className="font-mono text-xs break-all">{b.place}</span>
        </p>
      )}
      {b.problem && <p className="break-words">{b.problem}</p>}
      {b.whileRunning && (
        <p className="text-fg-muted">
          Taken while the project was running. A file that was written to just then may be damaged
          in it.
        </p>
      )}
    </li>
  );
}
