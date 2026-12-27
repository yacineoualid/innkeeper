// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { durationMs } from "@bufbuild/protobuf/wkt";
import { type Limit, LimitKind, LimitSchema, type LimitsReached, type Plan } from "@innkeeper/api";
import { formatCpu } from "./hosting.ts";
import { formatBytes } from "./nodes.ts";

const MiB = 1024 * 1024;
const GiB = 1024 * MiB;

/** What there is to know of a kind of limit (ADR-0035). */
export interface LimitInfo {
  kind: LimitKind;
  label: string;
  /** What the form's number is times this. */
  factor: number;
  min: number;
  max: number;
  /** Fractions of the unit are allowed. */
  fractions?: boolean;
  /** It always has a number; for all others, an empty field is no limit. */
  required?: boolean;
  /** It is allowed or not, without a number. */
  choice?: boolean;
  hint?: string;
  /** The value for people. */
  text: (most: bigint) => string;
}

/** A size without a fraction where it has none, such as "10 GiB". */
const size = (bytes: bigint) => formatBytes(bytes).replace(".0 ", " ");

const count = (kind: LimitKind, label: string, hint?: string): LimitInfo => ({
  kind,
  label,
  factor: 1,
  min: 0,
  max: 100_000,
  hint,
  text: (n) => n.toLocaleString("en"),
});

const choice = (kind: LimitKind, label: string, hint?: string): LimitInfo => ({
  kind,
  label,
  factor: 1,
  min: 0,
  max: 0,
  choice: true,
  hint,
  text: () => "Not allowed",
});

/** Every kind of limit, in the order in which people see them. */
export const limitKinds: LimitInfo[] = [
  {
    kind: LimitKind.CPU,
    label: "CPU (percent)",
    factor: 1,
    min: 10,
    max: 6400,
    required: true,
    hint: "100 is one core.",
    text: (n) => formatCpu(Number(n)),
  },
  {
    kind: LimitKind.MEMORY,
    label: "Memory (MiB)",
    factor: MiB,
    min: 128,
    max: 262_144,
    required: true,
    text: size,
  },
  {
    kind: LimitKind.PROCESSES,
    label: "Processes",
    factor: 1,
    min: 10,
    max: 10_000,
    required: true,
    hint: "Processes and threads together.",
    text: (n) => n.toLocaleString("en"),
  },
  {
    kind: LimitKind.DISK_SPACE,
    label: "Disk space (GiB)",
    factor: GiB,
    min: 0.25,
    max: 1024 * 1024,
    fractions: true,
    hint: "Files and containers. Databases are not in it.",
    text: size,
  },
  count(LimitKind.SITES, "Sites"),
  count(LimitKind.DOMAINS, "Domains", "Of all sites together."),
  count(LimitKind.DATABASES, "Databases"),
  count(LimitKind.APPS, "Web apps and workers"),
  count(LimitKind.JOBS, "Scheduled jobs"),
  count(LimitKind.CONTAINER_APPS, "Container apps"),
  count(LimitKind.MAILBOXES, "Mailboxes", "Of all domains together."),
  {
    kind: LimitKind.MAIL_RECIPIENTS,
    label: "Recipients of mail an hour",
    factor: 1,
    min: 1,
    max: 1_000_000,
    hint: "For each mailbox, and as many for its sites and apps together.",
    text: (n) => `${n.toLocaleString("en")} an hour`,
  },
  choice(LimitKind.SSH, "SSH and the terminal"),
  {
    kind: LimitKind.DISK_SPEED,
    label: "Disk speed (MB/s)",
    fractions: true,
    factor: 1_000_000,
    min: 1,
    max: 100_000,
    hint: "To read, and as much to write.",
    text: (n) => `${(Number(n) / 1e6).toLocaleString("en")} MB/s`,
  },
  {
    kind: LimitKind.DISK_OPERATIONS,
    label: "Disk operations (each second)",
    factor: 1,
    min: 50,
    max: 10_000_000,
    hint: "Reads, and as many writes.",
    text: (n) => `${n.toLocaleString("en")} a second`,
  },
  {
    kind: LimitKind.NETWORK_SPEED,
    label: "Network speed (Mbit/s)",
    fractions: true,
    factor: 1_000_000,
    min: 1,
    max: 100_000,
    hint: "What its own programs send, not its sites’ pages.",
    text: (n) => `${(Number(n) / 1e6).toLocaleString("en")} Mbit/s`,
  },
  {
    kind: LimitKind.PHP_REQUESTS,
    label: "PHP requests at once",
    factor: 1,
    min: 1,
    max: 10_000,
    hint: "Of all sites together. Others wait up to 10 seconds.",
    text: (n) => n.toLocaleString("en"),
  },
  {
    kind: LimitKind.DATABASE_CONNECTIONS,
    label: "Database connections",
    factor: 1,
    min: 1,
    max: 1000,
    hint: "To MariaDB, and as many to PostgreSQL. Without a limit, each database user has 20.",
    text: (n) => n.toLocaleString("en"),
  },
  choice(
    LimitKind.DIRECT_MAIL,
    "Mail straight to other servers",
    "Port 25. Mail through a provider works in any case.",
  ),
];

/**
 * What a personal server limits: how much of the server a project may take, and
 * not what it may have (ADR-0035, decision 21).
 */
export const shareKinds: LimitInfo[] = limitKinds.filter((k) =>
  [
    LimitKind.CPU,
    LimitKind.MEMORY,
    LimitKind.PROCESSES,
    LimitKind.DISK_SPACE,
    LimitKind.DISK_SPEED,
    LimitKind.NETWORK_SPEED,
    LimitKind.MAIL_RECIPIENTS,
  ].includes(k.kind),
);

/** What is known of a kind; undefined for one of a newer version. */
export const limitInfo = (kind: LimitKind) => limitKinds.find((k) => k.kind === kind);

/** What a plan and the project's own limits say, without the extras on top (ADR-0045). */
export const withoutExtras = <
  T extends { most?: bigint; extra: bigint; less: boolean; later?: bigint },
>(
  limits: T[],
): T[] =>
  limits.map((l) => {
    const most = l.less ? l.later : l.most;
    const own = most === undefined ? undefined : most - l.extra;
    return { ...l, most: own, extra: 0n, less: false, later: undefined };
  });

/** A kind's name without its unit, such as "Memory". */
export const limitName = (info: LimitInfo) => info.label.replace(/ \([^)]*\)$/, "");

/** A limit for people, such as "10 GiB" or "No limit". */
export function describeLimit(limit: Pick<Limit, "kind" | "most">): string {
  const info = limitInfo(limit.kind);
  if (limit.most === undefined) return info?.choice ? "Allowed" : "No limit";
  if (limit.most === 0n && !info?.choice) return "None";
  return info ? info.text(limit.most) : limit.most.toString();
}

/** The most telling limits of a plan in one line. */
export function describePlan(plan: Pick<Plan, "limits">): string {
  // For one, for several, and without a limit.
  const shown: [LimitKind, string, string, string][] = [
    [LimitKind.CPU, "", "", ""],
    [LimitKind.MEMORY, "memory", "memory", ""],
    [LimitKind.DISK_SPACE, "disk space", "disk space", "no limit on disk space"],
    [LimitKind.SITES, "site", "sites", "any number of sites"],
    [LimitKind.DATABASES, "database", "databases", "any number of databases"],
    [LimitKind.CONTAINER_APPS, "container app", "container apps", "any number of container apps"],
    [LimitKind.MAILBOXES, "mailbox", "mailboxes", "any number of mailboxes"],
  ];
  return shown
    .map(([kind, one, many, any]) => {
      const most = plan.limits.find((l) => l.kind === kind)?.most;
      if (most === undefined) return any;
      if (most === 0n) return `no ${many}`;
      return `${describeLimit({ kind, most })} ${most === 1n ? one : many}`.trim();
    })
    .filter(Boolean)
    .join(" · ");
}

/** Limits as the strings of a form's inputs, by kind. A choice is "yes" or "no". */
export type PlanDraft = Partial<Record<LimitKind, string>>;

/** The draft that shows limits. Kinds that are not among them are left out. */
export function planDraft(limits: Pick<Limit, "kind" | "most">[]): PlanDraft {
  const out: PlanDraft = {};
  for (const l of limits) {
    const info = limitInfo(l.kind);
    if (!info) continue;
    if (info.choice) out[l.kind] = l.most === 0n ? "no" : "yes";
    else if (l.most === undefined) out[l.kind] = "";
    else {
      const n = Number(l.most) / info.factor;
      // All the memory of a server is seldom a whole number of MiB.
      out[l.kind] = String(info.fractions ? n : Math.floor(n));
    }
  }
  return out;
}

/** What a field accepts, for a message. */
function range(info: LimitInfo): string {
  const n = (v: number) => v.toLocaleString("en");
  const span = `${info.fractions ? "a number" : "a whole number"} from ${n(info.min)} to ${n(info.max)}`;
  return info.required ? span : `${span}, or empty for no limit`;
}

/** One limit of a draft, or why it is none. */
export function limitOf(info: LimitInfo, text: string): { limit: Limit } | { error: string } {
  const { kind } = info;
  const most = (v: bigint | undefined) => ({ limit: create(LimitSchema, { kind, most: v }) });
  if (info.choice) return most(text === "no" ? 0n : undefined);
  const wanted = text.trim();
  if (wanted === "" && !info.required) return most(undefined);
  const n = Number(wanted);
  if (
    wanted === "" ||
    !(n >= info.min && n <= info.max) ||
    (!info.fractions && !Number.isInteger(n))
  ) {
    return { error: `${limitName(info)} must be ${range(info)}.` };
  }
  return most(BigInt(Math.round(n * info.factor)));
}

/** The limits that a draft gives, or why it gives none. */
export function planLimits(draft: PlanDraft): { limits: Limit[] } | { error: string } {
  const limits: Limit[] = [];
  for (const info of limitKinds) {
    const text = draft[info.kind];
    if (text === undefined) continue;
    const one = limitOf(info, text);
    if ("error" in one) return one;
    limits.push(one.limit);
  }
  return { limits };
}

/** A plan to begin with, before anybody changed it. */
interface Starter {
  name: string;
  description: string;
  limits: Limit[];
}

/** In the order of limitKinds; undefined is no limit, or allowed. */
const starter = (name: string, description: string, ...n: (number | undefined)[]): Starter => ({
  name,
  description,
  limits: limitKinds.map((info, i) => {
    const v = n[i];
    return create(LimitSchema, {
      kind: info.kind,
      most: v === undefined ? undefined : BigInt(v * info.factor),
    });
  }),
});

/** The three plans that Innkeeper offers to begin with. */
export const starterPlans: Starter[] = [
  starter(
    "Small",
    "One site, such as a WordPress",
    ...[100, 1024, 100, 10, 1, 5, 2, 1, 5, 0, 10, 100],
    ...[undefined, 50, 1000, 100, 10, 20, 0],
  ),
  starter(
    "Medium",
    "A few sites and apps",
    ...[200, 2048, 200, 25, 5, 25, 10, 5, 20, 2, 50, 300],
    ...[undefined, 100, 2000, 200, 20, 40, 0],
  ),
  starter(
    "Large",
    "Many sites, or a busy one",
    ...[400, 4096, 400, 100, 25, 100, 50, 20, 50, 10, 200, 1000],
    ...[undefined, 200, 4000, 500, 40, 100, 0],
  ),
];

/** A time for people, such as "4 minutes" or "2 hours". */
export function describeTime(ms: number): string {
  const minutes = ms / 60_000;
  if (minutes < 1) return "less than a minute";
  const [n, unit] = minutes < 90 ? [minutes, "minute"] : [minutes / 60, "hour"];
  const whole = Math.round(n as number);
  return `${whole.toLocaleString("en")} ${unit}${whole === 1 ? "" : "s"}`;
}

/** What came of a project's limits, each as a sentence, the worst first. */
export function describeReached(reached: LimitsReached | undefined): string[] {
  if (!reached) return [];
  const out: string[] = [];
  const count = (n: bigint, one: string, many: string) => {
    if (n === 1n) out.push(one);
    else if (n > 1n) out.push(`${n.toLocaleString("en")} ${many}`);
  };
  count(
    reached.visitorsRefused,
    "One visitor read that a site is busy: all PHP requests that it may have at once were in use.",
    "visitors read that a site is busy: all PHP requests that it may have at once were in use.",
  );
  count(
    reached.programsEnded,
    "One program was ended, as the memory was used up.",
    "programs were ended, as the memory was used up.",
  );
  count(
    reached.programsRefused,
    "One program could not start, as there were too many.",
    "programs could not start, as there were too many.",
  );
  count(
    reached.connectionsRefused,
    "One connection to a database was refused, as there were too many.",
    "connections to databases were refused, as there were too many.",
  );
  count(
    reached.recipientsRefused,
    "One recipient of its mail had to wait, as it had written to as many as it may in an hour.",
    "recipients of its mail had to wait, as it had written to as many as it may in an hour.",
  );
  const full = reached.connectionsFull ? durationMs(reached.connectionsFull) : 0;
  if (full >= 60_000) {
    out.push(`All connections to a database server were in use for ${describeTime(full)}.`);
  }
  const slowed = reached.slowed ? durationMs(reached.slowed) : 0;
  if (slowed >= 1000) {
    out.push(`It was slowed down for ${describeTime(slowed)}, as it had used up its CPU.`);
  }
  return out;
}
