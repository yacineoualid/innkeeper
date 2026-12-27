// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { type Account, AccountState, type Limits, LimitsSchema, type Server } from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";
import { sentence } from "./format.ts";
import { formatBytes } from "./nodes.ts";

const MiB = 1024n * 1024n;

/** The ranges the control plane accepts for limits (ADR-0013). */
export const limitRanges = {
  cpuPercent: { min: 10, max: 6400 },
  memoryMiB: { min: 128, max: 256 * 1024 },
  processes: { min: 10, max: 10_000 },
  diskGiB: { min: 0.25, max: 1024 * 1024 },
} as const;

/** An account name: 3 to 16 lowercase letters and digits, starting with a letter. */
export const namePattern = /^[a-z][a-z0-9]{2,15}$/;

/** Why name cannot be an account name, or undefined if it can. Reserved names are checked by the control plane. */
export function checkName(name: string): string | undefined {
  if (name === "") return "Enter a name.";
  if (!namePattern.test(name)) {
    return "Use 3 to 16 lowercase letters and digits, starting with a letter.";
  }
  return undefined;
}

const states: Record<AccountState, { label: string; tone: Tone }> = {
  [AccountState.UNSPECIFIED]: { label: "Unknown", tone: "neutral" },
  [AccountState.WAITING]: { label: "Waiting", tone: "neutral" },
  [AccountState.APPLYING]: { label: "Applying", tone: "info" },
  [AccountState.READY]: { label: "Ready", tone: "success" },
  [AccountState.DEGRADED]: { label: "Degraded", tone: "warning" },
  [AccountState.FAILED]: { label: "Failed", tone: "danger" },
  [AccountState.REMOVING]: { label: "Removing", tone: "neutral" },
  [AccountState.SERVER_REMOVED]: { label: "Server removed", tone: "warning" },
  [AccountState.LAST_BACKUP]: { label: "Last backup", tone: "info" },
  [AccountState.RESTORING]: { label: "Being put back", tone: "info" },
  [AccountState.DATA_MISSING]: { label: "Data missing", tone: "danger" },
  [AccountState.SUSPENDED]: { label: "Suspended", tone: "warning" },
};

/** A label and a colour tone for an account's state. */
export function describeState(state: AccountState): { label: string; tone: Tone } {
  return states[state] ?? states[AccountState.UNSPECIFIED];
}

/** States that should change on their own within seconds. */
const moving = new Set([
  AccountState.WAITING,
  AccountState.APPLYING,
  AccountState.REMOVING,
  AccountState.LAST_BACKUP,
  AccountState.RESTORING,
]);

/**
 * How often the Accounts page refreshes: every 3 seconds while a change is
 * on its way to a server, otherwise every 15.
 */
export function refreshInterval(accounts: Account[]): number {
  return accounts.some((a) => moving.has(a.state)) ? 3_000 : 15_000;
}

/** A sentence for what the account's server reported, when that matters. */
export function stateDetail(account: Account): string | undefined {
  switch (account.state) {
    case AccountState.WAITING:
      return "Innkeeper is about to send the account to its server.";
    case AccountState.APPLYING:
      return `Waiting for ${account.nodeName || "its server"} to apply the latest change. A server that is offline applies it when it reconnects.`;
    case AccountState.DEGRADED:
    case AccountState.FAILED:
      return [
        account.message ? sentence(account.message) : "The server gave no details.",
        account.reason && `(${account.reason})`,
      ]
        .filter(Boolean)
        .join(" ");
    case AccountState.REMOVING:
      return `${account.nodeName || "Its server"} is deleting the account.`;
    case AccountState.LAST_BACKUP:
      return "It is backed up a last time. Once that is done, it is removed.";
    case AccountState.RESTORING:
      return "It is put back from its backup. Until its data is there, its sites are closed to visitors and nothing of it runs.";
    case AccountState.DATA_MISSING:
      return "Its data could not all be put back, so its sites are closed to visitors and nothing of it runs. Open the project in the panel to try again.";
    case AccountState.SUSPENDED:
      return "Its sites say that they are not available, nothing of it runs, and nobody can sign in to it or to its mailboxes. Mail that comes in is kept.";
    case AccountState.SERVER_REMOVED:
      return `${account.nodeName || "Its server"} was removed from the installation, so the account cannot change any more. Remove the account to free its name.`;
    default:
      return undefined;
  }
}

/** Which accounts a list shows. */
export type Shown = "all" | "suspended" | "limits" | "problems";

/** Whether an account is one of those that a list shows, and has all words of a search in its name or its customer's. */
export function isShown(account: Account, shown: Shown, search: string): boolean {
  const words = search.toLowerCase().split(/\s+/).filter(Boolean);
  const text = `${account.name} ${account.customerName} ${account.planName} ${account.nodeName}`;
  if (!words.every((w) => text.toLowerCase().includes(w))) return false;
  switch (shown) {
    case "all":
      return true;
    case "suspended":
      return !!account.suspension;
    case "limits":
      return account.reached.length > 0;
    case "problems":
      return (
        hasProblem(account) ||
        account.removalProblem !== "" ||
        account.state === AccountState.DATA_MISSING ||
        account.state === AccountState.SERVER_REMOVED
      );
  }
}

/** The names of accounts in a sentence, or how many they are. */
export function describeNames(accounts: Pick<Account, "name">[]): string {
  const [only] = accounts;
  return accounts.length === 1 && only ? only.name : `${accounts.length} projects`;
}

/** Whether an account's server reported a problem. */
export function hasProblem(account: Account): boolean {
  return account.state === AccountState.DEGRADED || account.state === AccountState.FAILED;
}

/** Whether an account can still be changed or removed from the console. */
export function canChange(account: Account): boolean {
  return account.state !== AccountState.REMOVING;
}

/** CPU as cores, such as "1 CPU" or "1.5 CPUs". */
export function formatCpu(percent: number): string {
  const cores = percent / 100;
  return `${cores.toLocaleString("en", { maximumFractionDigits: 2 })} ${cores > 1 ? "CPUs" : "CPU"}`;
}

/** Limits in one line, such as "1 CPU · 1.0 GiB memory · 100 processes". */
export function describeLimits(limits: Limits | undefined): string {
  if (!limits) return "";
  return [
    formatCpu(limits.cpuPercent),
    `${formatBytes(limits.memoryBytes)} memory`,
    `${limits.processes} processes`,
  ].join(" · ");
}

/** What an account has on the disk, and may have, such as "3.2 GiB of 10 GiB". */
export function describeDisk(account: Pick<Account, "disk" | "limits">): string {
  const limit = account.limits?.diskBytes ?? 0n;
  const most = limit > 0n ? formatBytes(limit) : "no limit";
  const disk = account.disk;
  if (!disk) return limit > 0n ? `Up to ${most}` : "No limit";
  const used = formatBytes(disk.usedBytes);
  return limit > 0n ? `${used} of ${most}` : `${used}, ${most}`;
}

/** What an account's limit on disk space leaves; undefined without a limit that holds. */
export function diskLeft(account: Pick<Account, "disk" | "limits">): bigint | undefined {
  const limit = account.limits?.diskBytes ?? 0n;
  if (!account.disk || limit === 0n) return undefined;
  return limit > account.disk.usedBytes ? limit - account.disk.usedBytes : 0n;
}

/** The number of files, once that runs out before the space does. */
export function describeFiles(account: Pick<Account, "disk" | "limits">): string | undefined {
  const { disk, limits } = account;
  if (!disk || !limits?.diskBytes || disk.filesLimit === 0n) return undefined;
  const files = Number(disk.files) / Number(disk.filesLimit);
  if (files < 0.8 || files < Number(disk.usedBytes) / Number(limits.diskBytes)) return undefined;
  const n = (v: bigint) => v.toLocaleString("en");
  return `${n(disk.files)} of ${n(disk.filesLimit)} files and folders`;
}

/** Whether an account has a limit on disk space that its server does not hold it to yet. */
export const isDiskLimitIdle = (account: Pick<Account, "diskLimited" | "limits" | "state">) =>
  !account.diskLimited &&
  account.state !== AccountState.SERVER_REMOVED &&
  (account.limits?.diskBytes ?? 0n) > 0n;

/** The accounts by what they have on the disk, the most first, and those that nobody measured last. */
export function byDiskSpace(accounts: Account[]): Account[] {
  const used = (a: Account) => a.disk?.usedBytes ?? -1n;
  return accounts.toSorted((a, b) => (used(a) === used(b) ? 0 : used(a) < used(b) ? 1 : -1));
}

/** A server in the drop-down list, such as "web-1 (online, 3 accounts)". */
export function describeServer(server: Server): string {
  const count = `${server.accounts} ${server.accounts === 1 ? "account" : "accounts"}`;
  return `${server.name} (${server.online ? "online" : "offline"}, ${count})`;
}

/** Limits as the strings of a form's inputs. */
export interface LimitsDraft {
  cpuPercent: string;
  memoryMiB: string;
  processes: string;
  /** Empty for no limit. */
  diskGiB: string;
}

/** The draft that shows limits. */
export function draftFrom(limits: Limits | undefined): LimitsDraft {
  if (!limits) return { cpuPercent: "", memoryMiB: "", processes: "", diskGiB: "" };
  return {
    cpuPercent: String(limits.cpuPercent),
    memoryMiB: String(limits.memoryBytes / MiB),
    processes: String(limits.processes),
    diskGiB: limits.diskBytes ? String(Number(limits.diskBytes / MiB) / 1024) : "",
  };
}

function whole(text: string, range: { min: number; max: number }): number | undefined {
  const value = Number(text.trim());
  if (text.trim() === "" || !Number.isInteger(value) || value < range.min || value > range.max) {
    return undefined;
  }
  return value;
}

/** The limits a draft gives, or why it gives none. */
export function limitsFrom(draft: LimitsDraft): { limits: Limits } | { error: string } {
  const r = limitRanges;
  const cpuPercent = whole(draft.cpuPercent, r.cpuPercent);
  if (cpuPercent === undefined) {
    return {
      error: `CPU must be a whole number from ${r.cpuPercent.min} to ${r.cpuPercent.max} percent.`,
    };
  }
  const memoryMiB = whole(draft.memoryMiB, r.memoryMiB);
  if (memoryMiB === undefined) {
    return {
      error: `Memory must be a whole number from ${r.memoryMiB.min} to ${r.memoryMiB.max} MiB.`,
    };
  }
  const processes = whole(draft.processes, r.processes);
  if (processes === undefined) {
    return {
      error: `Processes must be a whole number from ${r.processes.min} to ${r.processes.max}.`,
    };
  }
  let diskBytes = 0n;
  if (draft.diskGiB.trim() !== "") {
    const gib = Number(draft.diskGiB.trim());
    if (!(gib >= r.diskGiB.min && gib <= r.diskGiB.max)) {
      return {
        error: `Disk space must be a number from ${r.diskGiB.min} to ${r.diskGiB.max} GiB, or empty for no limit.`,
      };
    }
    diskBytes = BigInt(Math.round(gib * 1024)) * MiB;
  }
  return {
    limits: create(LimitsSchema, {
      cpuPercent,
      memoryBytes: BigInt(memoryMiB) * MiB,
      processes,
      diskBytes,
    }),
  };
}
