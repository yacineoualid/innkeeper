// SPDX-License-Identifier: AGPL-3.0-only

import { timestampMs } from "@bufbuild/protobuf/wkt";
import { useQuery } from "@connectrpc/connect-query";
import {
  type Backup,
  BackupKind,
  BackupService,
  BackupState,
  type Site,
  SiteKind,
} from "@innkeeper/api";
import { Button, buttonClasses, Card, Notice } from "@innkeeper/ui";
import { Link } from "@tanstack/react-router";
import { AppWindow, Boxes, Database, Folder, type LucideIcon, Mail } from "lucide-react";
import type { ReactNode } from "react";
import { backupKinds } from "../../../lib/backups.ts";
import { backupDay, takenAt } from "../../../lib/copies.ts";
import { capital, inWords } from "../../../lib/format.ts";
import { clockTime } from "../../../lib/glance.ts";
import { formatBytes } from "../../../lib/nodes.ts";
import { projectPath, sectionParams } from "../../../lib/projects.ts";
import type { BackupPart } from "../BackupContents.tsx";
import { GoBack } from "../first/GoBack.tsx";

const list = (all: string[]) =>
  all.length > 4
    ? `${all.slice(0, 3).join(", ")} and ${all.length - 3} more`
    : all.length < 2
      ? (all[0] ?? "")
      : `${all.slice(0, -1).join(", ")} and ${all.at(-1)}`;

/** What one can have back from the backup of a day: a site, or a part of all that is in it. */
export function ThatDay({
  projectId,
  backup: b,
  backups,
  sites,
  canManage,
  canTake,
}: {
  projectId: string;
  backup: Backup;
  backups: Backup[];
  sites: Site[];
  canManage: boolean;
  /** Whether they may download what is in it. */
  canTake: boolean;
}) {
  // The server reads the backup for them, which takes a second or more.
  const quiet = {
    enabled: canTake,
    staleTime: 10 * 60_000,
    retry: false,
    refetchOnWindowFocus: false,
  } as const;
  const of = { backupId: b.id };
  const boxes = useQuery(BackupService.method.listBackupMailboxes, of, quiet).data?.mailboxes ?? [];
  const databases =
    useQuery(BackupService.method.listBackupDatabases, of, quiet).data?.databases ?? [];
  const apps = useQuery(BackupService.method.listBackupContainerApps, of, quiet).data?.apps ?? [];
  const at = takenAt(b);
  // One that was made later is not in it. An app's own files are among the others.
  const then = sites.filter(
    (s) => s.kind !== SiteKind.APP && (!s.createdAt || timestampMs(s.createdAt) < at.getTime()),
  );
  const part = (which?: BackupPart) => ({
    to: projectPath,
    params: { ...sectionParams(projectId, "backups"), item: b.id, part: which },
  });
  const look = canManage ? "Which one…" : "Look inside";
  return (
    <Card title={backupDay(b)} description={`Made at ${clockTime(at)}, ${formatBytes(b.bytes)}`}>
      <div className="flex flex-col gap-2 text-sm">
        {b.kind !== BackupKind.NIGHTLY && b.kind !== BackupKind.UNSPECIFIED && (
          <p className="text-fg-muted">{backupKinds[b.kind]}.</p>
        )}
        {b.state === BackupState.INCOMPLETE && (
          <Notice tone="warning" title="Something is missing in this one">
            {b.problem}
          </Notice>
        )}
        {b.whileRunning && (
          <p className="text-fg-muted">
            It was taken while the project was running. A file that was written to just then may be
            damaged in it.
          </p>
        )}
        {canTake ? (
          <>
            <p className="text-fg-muted">
              {canManage
                ? "What do you want back? Before anything takes the place of what is there now, we keep that for a week."
                : "You can take along what is in it."}
            </p>
            <ul aria-label="What is in it" className="divide-y divide-line">
              {canManage &&
                then.map((s) => (
                  <Row
                    key={s.id}
                    icon={AppWindow}
                    title={s.name}
                    says={
                      s.kind === SiteKind.STATIC ? "All of its files" : "Its files and its database"
                    }
                  >
                    <GoBack key={b.id} site={s} backups={backups} first={b}>
                      <Button aria-label={`Bring it back…: ${s.name}`}>Bring it back…</Button>
                    </GoBack>
                  </Row>
                ))}
              <Row
                icon={Folder}
                title="A file or a folder"
                says={b.files === 1n ? "1 file" : `${b.files.toLocaleString("en")} files`}
              >
                <Link {...part("files")} className={buttonClasses()}>
                  Look inside
                </Link>
              </Row>
              {boxes.length > 0 && (
                <Row
                  icon={Mail}
                  title="Mail"
                  says={`${boxes.length === 1 ? "One mailbox" : `${capital(inWords(boxes.length))} mailboxes`}${canManage ? ". Only what is missing is added" : ""}`}
                >
                  <Link {...part("mail")} aria-label={`${look}: mail`} className={buttonClasses()}>
                    {look}
                  </Link>
                </Row>
              )}
              {databases.length > 0 && (
                <Row
                  icon={Database}
                  title="A database alone"
                  says={list(databases.map((d) => d.name))}
                >
                  <Link
                    {...part("databases")}
                    aria-label={`${look}: databases`}
                    className={buttonClasses()}
                  >
                    {look}
                  </Link>
                </Row>
              )}
              {apps.length > 0 && (
                <Row icon={Boxes} title="Data of an app" says={list(apps.map((a) => a.name))}>
                  <Link {...part("apps")} aria-label={`${look}: apps`} className={buttonClasses()}>
                    {look}
                  </Link>
                </Row>
              )}
            </ul>
            <p>
              <Link {...part()} className="font-medium underline underline-offset-4">
                {canManage
                  ? "Several things at once, or beside what is there"
                  : "All that is in it, on one page"}
              </Link>
            </p>
          </>
        ) : (
          <p className="text-fg-muted">
            Your role does not include what is in it. Whoever manages the project can bring it back.
          </p>
        )}
      </div>
    </Card>
  );
}

function Row({
  icon: Icon,
  title,
  says,
  children,
}: {
  icon: LucideIcon;
  title: string;
  says: string;
  children: ReactNode;
}) {
  return (
    <li className="flex flex-wrap items-center gap-x-4 gap-y-2 py-3.5">
      <Icon aria-hidden size={20} className="shrink-0 text-fg-muted" />
      <span className="flex min-w-0 flex-[1_1_12rem] flex-col">
        <span className="font-semibold [overflow-wrap:anywhere]">{title}</span>{" "}
        <span className="text-fg-muted [overflow-wrap:anywhere]">{says}</span>
      </span>
      {children}
    </li>
  );
}
