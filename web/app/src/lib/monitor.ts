// SPDX-License-Identifier: AGPL-3.0-only

import { type Duration, durationMs, type Timestamp, timestampMs } from "@bufbuild/protobuf/wkt";
import { AlertKind, type Disk, ServerService, TimeRange, type Window } from "@innkeeper/api";
import { formatBytes } from "./nodes.ts";

/** The time ranges to choose from, shortest first. */
export const ranges = [
  { value: "hour", label: "Hour", range: TimeRange.HOUR },
  { value: "day", label: "Day", range: TimeRange.DAY },
  { value: "week", label: "Week", range: TimeRange.WEEK },
  { value: "quarter", label: "90 days", range: TimeRange.QUARTER },
] as const;

export type RangeName = (typeof ranges)[number]["value"];

export function rangeOf(name: RangeName): TimeRange {
  return ranges.find((r) => r.value === name)?.range ?? TimeRange.HOUR;
}

/** A server measures once a minute. */
export const measuredEvery = 60_000;

/** The time that a chart covers, in milliseconds. */
export function chartWindow(w: Window | undefined): { from: number; until: number; step: number } {
  return {
    from: w?.from ? timestampMs(w.from) : 0,
    until: w?.until ? timestampMs(w.until) : 1,
    step: w?.step ? durationMs(w.step as Duration) : 60_000,
  };
}

export const moment = (at: Timestamp | undefined) => (at ? timestampMs(at) : 0);

/** A share for people, such as "42%", or "0.4%" for a small one. */
export function formatShare(share: number): string {
  const percent = share * 100;
  return `${percent.toFixed(percent > 0 && percent < 1 ? 1 : 0)}%`;
}

/** A size that may be a fraction, as on an axis or as an average. */
export const formatSize = (bytes: number) => formatBytes(BigInt(Math.round(bytes)));

/** How much there is of something, with the unit once if it is the same, such as "37.1 of 64.0 GiB". */
export function ofSize(used: number, size: number): string {
  const [many, unit] = formatSize(used).split(" ");
  const whole = formatSize(size);
  return whole.endsWith(` ${unit}`) ? `${many} of ${whole}` : `${many} ${unit} of ${whole}`;
}

export const formatSpeed = (bytes: number) => `${formatSize(bytes)}/s`;

/** Processors in use, such as "0.25" or "3". */
export function formatProcessors(n: number): string {
  return n.toLocaleString(undefined, { maximumFractionDigits: n < 0.1 ? 3 : 2 });
}

export const formatLoad = (n: number) => n.toLocaleString(undefined, { maximumFractionDigits: 2 });

/** A number of requests a minute, such as "120" or "0.4". */
export function formatRate(n: number): string {
  return n.toLocaleString(undefined, { maximumFractionDigits: n < 10 ? 1 : 0 });
}

export const milliseconds = (d: Duration | undefined) => (d ? durationMs(d) : undefined);

/** How long an answer took, such as "35 ms" or "1.2 s". */
export function formatMilliseconds(ms: number | undefined): string {
  if (ms === undefined) return "–";
  if (Math.round(ms) < 1000) return `${Math.round(ms)} ms`;
  return `${(ms / 1000).toLocaleString(undefined, { maximumFractionDigits: 1 })} s`;
}

/** The same for a table: the edge does not tell times up to 50 ms apart. */
export function formatTypical(ms: number | undefined): string {
  return ms !== undefined && ms <= 50 ? "under 50 ms" : formatMilliseconds(ms);
}

/** How many requests failed, with their share, such as "12 (0.4%)". */
export function formatFailed(failed: bigint, requests: bigint): string {
  if (failed === 0n || requests === 0n) return "0";
  const share = Number(failed) / Number(requests);
  return `${failed.toLocaleString()} (${share < 0.001 ? "under 0.1%" : formatShare(share)})`;
}

/** The share of requests that were answered from the page cache. */
export function formatCached(cached: bigint, requests: bigint): string {
  if (cached === 0n || requests === 0n) return "–";
  const share = Number(cached) / Number(requests);
  return share < 0.001 ? "under 0.1%" : formatShare(share);
}

const kinds: Record<AlertKind, string> = {
  [AlertKind.UNSPECIFIED]: "Something else",
  [AlertKind.DISK]: "Disk filling up",
  [AlertKind.SERVICE]: "Service stopped",
  [AlertKind.SERVER]: "Server silent",
  [AlertKind.CERTIFICATE]: "Certificate",
  [AlertKind.SITE]: "Site down",
  [AlertKind.PROJECT]: "Disk space",
  [AlertKind.LIMIT]: "Limit reached",
  [AlertKind.DNSSEC]: "Domain not found",
  [AlertKind.MAIL]: "Mail stopped",
  [AlertKind.MAIL_LIST]: "Address on a list",
  [AlertKind.FILES]: "Harmful files",
  [AlertKind.BUSY]: "Busy newcomer",
};

/** What an alert is about, in a word or two. */
export function alertName(kind: AlertKind): string {
  return kinds[kind] ?? kinds[AlertKind.UNSPECIFIED];
}

const services: Record<ServerService, string> = {
  [ServerService.UNSPECIFIED]: "Another service",
  [ServerService.EDGE]: "The edge",
  [ServerService.WEB_SERVER]: "Apache",
  [ServerService.MARIADB]: "MariaDB",
  [ServerService.POSTGRESQL]: "PostgreSQL",
  [ServerService.NAME_SERVER]: "The name server",
  [ServerService.MAIL_SERVER]: "The mail server",
  [ServerService.MAILBOXES]: "The server for mailboxes",
  [ServerService.SPAM_FILTER]: "The spam filter",
  [ServerService.ATTACK_FILTER]: "Filter for attacks",
};

export function serviceName(s: ServerService): string {
  return services[s] ?? services[ServerService.UNSPECIFIED];
}

/** Whether a disk runs out of files before it runs out of space. */
export function shortOfFiles(d: Disk): boolean {
  return (
    d.files > 0n &&
    d.sizeBytes > 0n &&
    Number(d.filesUsed) / Number(d.files) > Number(d.usedBytes) / Number(d.sizeBytes)
  );
}
