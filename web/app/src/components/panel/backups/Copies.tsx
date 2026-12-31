// SPDX-License-Identifier: AGPL-3.0-only

import type { Backup, Restore } from "@innkeeper/api";
import { Badge, Button, Card } from "@innkeeper/ui";
import { useState } from "react";
import {
  backupKinds,
  backupSize,
  describeBackupState,
  describeItem,
  describeRestoreState,
  itemKey,
  mailBack,
  onlyMail,
  restoring,
} from "../../../lib/backups.ts";
import { formatTime } from "../../../lib/format.ts";

/** How many are shown until more are asked for. */
const few = 10;
const fewRestores = 2;

/** All copies that there are, and those that are not, with how each went. */
export function Copies({
  backups,
  here,
  opens,
  onOpen,
}: {
  backups: Backup[];
  /** The name of the place for backups, for the staff. */
  here?: string;
  /** Which of them one can look into. */
  opens: (b: Backup) => boolean;
  onOpen: (b: Backup) => void;
}) {
  const [all, setAll] = useState(false);
  return (
    <>
      <ul aria-label="Backups" className="-my-3 divide-y divide-line">
        {(all ? backups : backups.slice(0, few)).map((b) => (
          <BackupItem
            key={b.id}
            backup={b}
            here={here}
            onOpen={opens(b) ? () => onOpen(b) : undefined}
          />
        ))}
      </ul>
      {!all && backups.length > few && (
        <div className="mt-4">
          <Button onClick={() => setAll(true)}>Show all {backups.length}</Button>
        </div>
      )}
    </>
  );
}

/** What was put back from backups. */
export function Restores({ restores }: { restores: Restore[] }) {
  const [all, setAll] = useState(false);
  return (
    <section aria-label="Put back">
      <Card title="Put back">
        <ul className="-my-2 divide-y divide-line">
          {(all ? restores : restores.slice(0, fewRestores)).map((r) => (
            <RestoreEntry key={r.id} restore={r} />
          ))}
        </ul>
        {!all && restores.length > fewRestores && (
          <div className="mt-3">
            <Button size="sm" onClick={() => setAll(true)}>
              Show all {restores.length}
            </Button>
          </div>
        )}
      </Card>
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
        <p>On {formatTime(b.goneAt)} it was no longer in its place, and we did not delete it.</p>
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
