// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  type Backup,
  BackupProblemKind,
  BackupService,
  type BackupPlace as Place,
  type Restore,
} from "@innkeeper/api";
import { Badge, Button, Card, Notice, Switch } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import {
  backupKinds,
  backupSize,
  describeBackupState,
  describeItem,
  describeProblem,
  describeRestoreState,
  goesOn,
  itemKey,
  mailBack,
  onlyMail,
  placeAdvice,
  restoring,
  usable,
} from "../../lib/backups.ts";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import { formatBytes } from "../../lib/nodes.ts";
import { isStaff, useCurrentUser } from "../../lib/session.ts";
import { BackupContents } from "./BackupContents.tsx";
import { TakeAlong } from "./TakeAlong.tsx";

/** How many backups, and what was put back, are shown until more are asked for. */
const few = 10;
const fewRestores = 2;

/** A project's backups, and how it is backed up (ADR-0028). */
export function Backups({
  projectId,
  canManage,
  canTake = canManage,
}: {
  projectId: string;
  canManage: boolean;
  /** Whether they may download what is in backups, also if they can change nothing. */
  canTake?: boolean;
}) {
  const transport = useTransport();
  const staff = isStaff(useCurrentUser().data);
  const { data, error, isPending, refetch } = useQuery(
    BackupService.method.listBackups,
    { accountId: projectId },
    {
      refetchInterval: (query) =>
        query.state.data?.backups.some(goesOn) || query.state.data?.restores.some(restoring)
          ? 2_000
          : 60_000,
    },
  );
  const [busy, setBusy] = useState<"start" | "nightly">();
  const [failure, setFailure] = useState<string>();
  const [all, setAll] = useState(false);
  const [opened, setOpened] = useState<Backup>();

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
  const restores = data?.restores ?? [];
  if (opened) {
    return (
      <Card title="Backups">
        <BackupContents
          backup={opened}
          canManage={canManage}
          onClose={() => setOpened(undefined)}
          onStarted={() => {
            setOpened(undefined);
            void refetch();
          }}
        />
      </Card>
    );
  }
  return (
    <div className="flex flex-col gap-6">
      <Card title="Backups">
        <div className="flex flex-col gap-4">
          {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
          {isPending && <p className="text-fg-muted">Loading…</p>}
          {data && !place && (
            <Notice tone="warning">
              This project is not backed up: there is no place for backups yet.{" "}
              {staff ? (
                <>
                  Choose one in{" "}
                  <Link to="/console/settings" className="underline underline-offset-4">
                    Settings
                  </Link>
                  .
                </>
              ) : (
                "Your host chooses one."
              )}
            </Notice>
          )}
          {place && <PlaceNotes place={place} stored={data?.storedBytes ?? 0n} staff={staff} />}
          {data?.problems
            .filter(
              (p) => p.kind === BackupProblemKind.MISSING || p.kind === BackupProblemKind.GONE,
            )
            .map((p) => (
              <Notice key={p.kind} tone="danger">
                {describeProblem(p).text}
              </Notice>
            ))}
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
                onClick={() =>
                  void act("start", () => client.startBackup({ accountId: projectId }))
                }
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
          {canTake && !canManage && backups.some(usable) && (
            <Notice tone="info" title="You can take your data along">
              Look inside a backup to download files, databases and mailboxes from it.
            </Notice>
          )}
          {failure && <Notice tone="danger">{failure}</Notice>}
          {restores.length > 0 && <Restores restores={restores} />}
          {place && backups.length === 0 && (
            <p className="text-sm text-fg-muted">There are no backups yet.</p>
          )}
          {backups.length > 0 && (
            <ul aria-label="Backups" className="divide-y divide-line">
              {(all ? backups : backups.slice(0, few)).map((b) => (
                <BackupItem
                  key={b.id}
                  backup={b}
                  here={place?.name}
                  onOpen={canTake && usable(b) ? () => setOpened(b) : undefined}
                />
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
      {canTake && place && <TakeAlong backups={backups} canManage={canManage} />}
    </div>
  );
}

function PlaceNotes({ place, stored, staff }: { place: Place; stored: bigint; staff: boolean }) {
  return (
    <>
      <div className="flex flex-col gap-1 text-sm">
        <p>
          The project's files, its databases, the data of its container apps and its settings in
          Innkeeper are backed up, encrypted
          {place.name && (
            <>
              , to <span className="font-mono text-xs break-all">{place.name}</span>
            </>
          )}
          .{stored > 0n && ` Its backups take ${formatBytes(stored)} there.`}
        </p>
        <p className="text-fg-muted">
          While its files are copied, the project stands still, usually for a second or two:
          visitors wait and lose nothing.
        </p>
      </div>
      {placeAdvice(place, staff).map((advice) => (
        <Notice key={advice} tone="warning">
          {advice}
        </Notice>
      ))}
    </>
  );
}

/** What was put back from backups. */
function Restores({ restores }: { restores: Restore[] }) {
  const [all, setAll] = useState(false);
  return (
    <section
      aria-label="Put back"
      className="flex flex-col gap-2 rounded-md border border-line p-3"
    >
      <h3 className="text-sm font-medium">Put back</h3>
      <ul className="divide-y divide-line">
        {(all ? restores : restores.slice(0, fewRestores)).map((r) => (
          <RestoreEntry key={r.id} restore={r} />
        ))}
      </ul>
      {!all && restores.length > fewRestores && (
        <div>
          <Button size="sm" onClick={() => setAll(true)}>
            Show all {restores.length}
          </Button>
        </div>
      )}
    </section>
  );
}

function where(r: Restore): string {
  if (r.whole) return "the whole project";
  if (onlyMail(r.items)) return "into the mailbox";
  return r.inPlace ? "in place" : "beside what is there";
}

function RestoreEntry({ restore: r }: { restore: Restore }) {
  const { label, tone } = describeRestoreState(r.state);
  return (
    <li className="flex flex-col gap-1 py-2 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <span className="tabular-nums">{formatTime(r.createdAt)}</span>
        <Badge tone={tone}>{label}</Badge>
        <span className="text-fg-muted">
          From {formatTime(r.backupAt)}, {where(r)}
        </span>
      </div>
      <ul className="list-disc pl-5">
        {r.items.map((i) => (
          <li key={itemKey(i)} className="break-all">
            {describeItem(i)}
          </li>
        ))}
      </ul>
      {r.folder && (
        <p>
          The files are in <span className="font-mono text-xs break-all">{r.folder}</span> in the
          project's home.
          {r.items.some((i) => i.item.case === "containerApp") &&
            " The data of container apps is in container-data there."}
        </p>
      )}
      {!r.inPlace && !restoring(r) && r.items.some((i) => i.item.case === "database") && (
        <p className="text-fg-muted">
          Nobody has rights on a new database yet. Give them to a user under Databases, or look at
          it with the tools there.
        </p>
      )}
      {mailBack(r) && <p>{mailBack(r)}</p>}
      {r.problem && <p className="break-words">{r.problem}</p>}
    </li>
  );
}

function BackupItem({
  backup: b,
  here,
  onOpen,
}: {
  backup: Backup;
  here?: string;
  onOpen?: () => void;
}) {
  const { label, tone } = describeBackupState(b.state);
  const size = backupSize(b);
  return (
    <li className="flex flex-col gap-1 py-3 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <span className="tabular-nums">{formatTime(b.startedAt ?? b.createdAt)}</span>
        {b.goneAt ? <Badge tone="danger">Gone</Badge> : <Badge tone={tone}>{label}</Badge>}
        <span className="text-fg-muted">{backupKinds[b.kind]}</span>
        {onOpen && (
          <Button
            size="sm"
            className="ml-auto"
            aria-label={`Look inside the backup from ${formatTime(b.startedAt ?? b.createdAt)}`}
            onClick={onOpen}
          >
            Look inside
          </Button>
        )}
      </div>
      {size && <p className="text-fg-muted">{size}</p>}
      {b.place && b.place !== here && (
        <p className="text-fg-muted">
          In an earlier place, <span className="font-mono text-xs break-all">{b.place}</span>
        </p>
      )}
      {b.goneAt && (
        <p>
          On {formatTime(b.goneAt)} it was no longer in its place, and Innkeeper did not delete it.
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
