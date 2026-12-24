// SPDX-License-Identifier: AGPL-3.0-only

import { type Duration, durationMs, type Timestamp, timestampMs } from "@bufbuild/protobuf/wkt";
import { type Disk, ServerService, TimeRange, type Window } from "@innkeeper/api";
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

export const formatSpeed = (bytes: number) => `${formatSize(bytes)}/s`;

/** Processors in use, such as "0.25" or "3". */
export function formatProcessors(n: number): string {
  return n.toLocaleString(undefined, { maximumFractionDigits: n < 0.1 ? 3 : 2 });
}

export const formatLoad = (n: number) => n.toLocaleString(undefined, { maximumFractionDigits: 2 });

const services: Record<ServerService, string> = {
  [ServerService.UNSPECIFIED]: "Another service",
  [ServerService.EDGE]: "The edge",
  [ServerService.WEB_SERVER]: "Apache",
  [ServerService.MARIADB]: "MariaDB",
  [ServerService.POSTGRESQL]: "PostgreSQL",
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
