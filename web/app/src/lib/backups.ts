// SPDX-License-Identifier: AGPL-3.0-only

import {
  type Backup,
  BackupKind,
  type BackupPlace,
  type BackupProblem,
  BackupProblemKind,
  type BackupRetention,
  BackupState,
  OldVersions,
  type RemovedProject,
  type Restore,
  type RestoreItem,
  RestoreState,
} from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";
import { formatTime } from "./format.ts";
import { formatBytes } from "./nodes.ts";

// Backups of projects (ADR-0028).

export const backupKinds: Record<BackupKind, string> = {
  [BackupKind.UNSPECIFIED]: "Backup",
  [BackupKind.NIGHTLY]: "Nightly",
  [BackupKind.MANUAL]: "By hand",
  [BackupKind.BEFORE_RESTORE]: "Before something was put back; kept for 7 days",
  [BackupKind.LAST]: "Before the project was to be removed",
  [BackupKind.SUSPENDED]: "When the project was suspended",
};

const states: Record<BackupState, { label: string; tone: Tone }> = {
  [BackupState.UNSPECIFIED]: { label: "Unknown", tone: "neutral" },
  [BackupState.WAITING]: { label: "Waiting", tone: "neutral" },
  [BackupState.RUNNING]: { label: "Running", tone: "info" },
  [BackupState.SUCCEEDED]: { label: "Done", tone: "success" },
  [BackupState.INCOMPLETE]: { label: "Incomplete", tone: "warning" },
  [BackupState.FAILED]: { label: "Failed", tone: "danger" },
};

/** A backup's state, as a badge shows it. */
export function describeBackupState(state: BackupState): { label: string; tone: Tone } {
  return states[state] ?? states[BackupState.UNSPECIFIED];
}

/** Whether a backup waits or runs. */
export function goesOn(b: Backup): boolean {
  return b.state === BackupState.WAITING || b.state === BackupState.RUNNING;
}

/** Whether something can be put back from a backup. */
export function usable(b: Backup): boolean {
  return !b.goneAt && (b.state === BackupState.SUCCEEDED || b.state === BackupState.INCOMPLETE);
}

const restoreStates: Record<RestoreState, { label: string; tone: Tone }> = {
  [RestoreState.UNSPECIFIED]: { label: "Unknown", tone: "neutral" },
  [RestoreState.WAITING]: { label: "Waiting", tone: "neutral" },
  [RestoreState.BACKING_UP]: { label: "Backing up first", tone: "info" },
  [RestoreState.RUNNING]: { label: "Running", tone: "info" },
  [RestoreState.SUCCEEDED]: { label: "Done", tone: "success" },
  [RestoreState.INCOMPLETE]: { label: "Done, but not all", tone: "warning" },
  [RestoreState.FAILED]: { label: "Failed", tone: "danger" },
};

/** A restore's state, as a badge shows it. */
export function describeRestoreState(state: RestoreState): { label: string; tone: Tone } {
  return restoreStates[state] ?? restoreStates[RestoreState.UNSPECIFIED];
}

/** Whether a restore waits or runs. */
export function restoring(r: Restore): boolean {
  return (
    r.state === RestoreState.WAITING ||
    r.state === RestoreState.BACKING_UP ||
    r.state === RestoreState.RUNNING
  );
}

export const engineNames: Record<string, string> = { mariadb: "MariaDB", postgresql: "PostgreSQL" };

/** What tells a part of a backup from the others. */
export function itemKey(i: RestoreItem): string {
  switch (i.item.case) {
    case "database":
      return `database:${i.item.value.engine}:${i.item.value.name}`;
    case "containerApp":
      return `app:${i.item.value}`;
    case "mailbox":
      return `mail:${i.item.value.address}:${i.item.value.folder}`;
    default:
      return `file:${i.item.value ?? ""}`;
  }
}

/** A part of a backup, for people, such as "the database alice_shop". */
export function describeItem(i: RestoreItem): string {
  if (i.item.case === "database") {
    const { name, to } = i.item.value;
    return to && to !== name ? `the database ${name}, as ${to}` : `the database ${name}`;
  }
  if (i.item.case === "containerApp") return `the data of ${i.item.value}`;
  if (i.item.case === "mailbox") {
    const { address, folder } = i.item.value;
    return folder ? `${folder} of ${address}` : `the mail of ${address}`;
  }
  return i.item.value || "all of the home";
}

/** Whether a choice and a file are one in the other. */
export function overlaps(i: RestoreItem, file: string): boolean {
  if (i.item.case !== "file") return false;
  const other = i.item.value;
  const has = (dir: string, p: string) => dir === "" || p === dir || p.startsWith(`${dir}/`);
  return has(other, file) || has(file, other);
}

/** Whether only mail is put back, which goes neither beside nor in place. */
export const onlyMail = (items: RestoreItem[]) =>
  items.length > 0 && items.every((i) => i.item.case === "mailbox");

/** How many messages, such as "1,204 messages". */
export const messagesText = (n: bigint) =>
  n === 1n ? "1 message" : `${n.toLocaleString("en")} messages`;

/** What came back into mailboxes, once a restore ended; empty if that says nothing. */
export function mailBack(r: Restore): string {
  const ended = r.state === RestoreState.SUCCEEDED || r.state === RestoreState.INCOMPLETE;
  if (!ended || !r.items.some((i) => i.item.case === "mailbox")) return "";
  if (r.messages === 0n) return "No message was missing.";
  return `${messagesText(r.messages)} came back.`;
}

/** What a backup holds, such as "1,204 files, 61.0 MiB; 1.2 MiB added". */
export function backupSize(b: Backup): string {
  if (b.state !== BackupState.SUCCEEDED && b.state !== BackupState.INCOMPLETE) return "";
  const files = b.files === 1n ? "1 file" : `${b.files.toLocaleString("en")} files`;
  return `${files}, ${formatBytes(b.bytes)}; ${formatBytes(b.addedBytes)} added`;
}

/** What is wrong with a project's backups: a badge's label and tone, and a sentence. */
export function describeProblem(p: BackupProblem): { label: string; tone: Tone; text: string } {
  const which = p.at ? `The backup of ${formatTime(p.at)}` : "The last backup";
  const more = p.detail ? ` ${p.detail}` : "";
  switch (p.kind) {
    case BackupProblemKind.FAILED:
      return { label: "Failed", tone: "danger", text: `${which} failed.${more}` };
    case BackupProblemKind.INCOMPLETE:
      return {
        label: "Incomplete",
        tone: "warning",
        text: `${which} is incomplete.${more}`,
      };
    case BackupProblemKind.DAMAGED:
      return {
        label: "Damaged",
        tone: "danger",
        text: `The backups may be damaged.${more} A new backup stores again what is missing.`,
      };
    case BackupProblemKind.GONE:
      return {
        label: "Gone",
        tone: "danger",
        text: `Earlier backups are gone.${more} If nobody did so by hand, somebody else has the key to the place where they are: change it, and see the guide on backups for how a bucket brings them back.`,
      };
    case BackupProblemKind.MISSING:
      return {
        label: "Missing",
        tone: "danger",
        text: `There has been no good backup ${p.goodAt ? `since ${formatTime(p.goodAt)}` : "yet"}.${more}`,
      };
    default:
      return { label: "Problem", tone: "warning", text: p.detail };
  }
}

/**
 * How often the list of removed projects refreshes: every 5 seconds while
 * something keeps one from being put back, which may pass, otherwise every 30.
 */
export function removedInterval(projects: RemovedProject[]): number {
  return projects.some((p) => p.obstacle !== "") ? 5_000 : 30_000;
}

/**
 * What a place for backups does not protect from, as sentences; none if there
 * is nothing to say. What only the host can mend is said to the staff.
 */
export function placeAdvice(p: BackupPlace, staff = true): string[] {
  const out: string[] = [];
  if (p.sameDisk) {
    out.push(
      "The backups are on the same disk as the projects. They help against mistakes, but if the disk or the server is lost, they are lost too.",
    );
  }
  if (staff && p.oldVersions === OldVersions.NOT_KEPT) {
    out.push(
      "The bucket does not keep old versions. Somebody who breaks into the server could delete the backups with its key. The guide on backups says how to turn versioning on.",
    );
  }
  return out;
}

/** The time to keep backups that applies when nothing else is chosen. */
export const defaultRetention = { days: 7, weeks: 4, months: 6 };

/** How long backups are kept, such as "Every backup for 7 days, then one a week for 4 weeks". */
export function describeRetention(k: BackupRetention | undefined): string {
  const { days, weeks, months } = k?.days ? k : defaultRetention;
  const count = (n: number, unit: string) => `${n} ${unit}${n === 1 ? "" : "s"}`;
  const parts = [`Every backup for ${count(days, "day")}`];
  if (weeks > 0) parts.push(`then one a week for ${count(weeks, "week")}`);
  if (months > 0) parts.push(`then one a month for ${count(months, "month")}`);
  return parts.join(", ");
}
