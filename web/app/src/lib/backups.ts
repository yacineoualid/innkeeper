// SPDX-License-Identifier: AGPL-3.0-only

import {
  type Backup,
  BackupKind,
  type BackupPlace,
  type BackupRetention,
  BackupState,
  OldVersions,
} from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";
import { formatBytes } from "./nodes.ts";

// Backups of projects (ADR-0028).

export const backupKinds: Record<BackupKind, string> = {
  [BackupKind.UNSPECIFIED]: "Backup",
  [BackupKind.NIGHTLY]: "Nightly",
  [BackupKind.MANUAL]: "By hand",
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

/** What a backup holds, such as "1,204 files, 61.0 MiB; 1.2 MiB added". */
export function backupSize(b: Backup): string {
  if (b.state !== BackupState.SUCCEEDED && b.state !== BackupState.INCOMPLETE) return "";
  const files = b.files === 1n ? "1 file" : `${b.files.toLocaleString("en")} files`;
  return `${files}, ${formatBytes(b.bytes)}; ${formatBytes(b.addedBytes)} added`;
}

/** What a place for backups does not protect from, as sentences; none if there is nothing to say. */
export function placeAdvice(p: BackupPlace): string[] {
  const out: string[] = [];
  if (p.sameDisk) {
    out.push(
      "The backups are on the same disk as the projects. They help against mistakes, but if the disk or the server is lost, they are lost too.",
    );
  }
  if (p.oldVersions === OldVersions.NOT_KEPT) {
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
