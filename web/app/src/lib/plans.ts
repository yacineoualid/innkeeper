// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { type Limit, LimitKind, LimitSchema, type Plan } from "@innkeeper/api";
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
  {
    kind: LimitKind.SSH,
    label: "SSH and the terminal",
    factor: 1,
    min: 0,
    max: 0,
    choice: true,
    text: () => "Not allowed",
  },
];

/** What is known of a kind; undefined for one of a newer version. */
export const limitInfo = (kind: LimitKind) => limitKinds.find((k) => k.kind === kind);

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

const starter = (name: string, description: string, ...n: number[]): Starter => ({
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
  starter("Small", "One site, such as a WordPress", 100, 1024, 100, 10, 1, 5, 2, 1, 5, 0),
  starter("Medium", "A few sites and apps", 200, 2048, 200, 25, 5, 25, 10, 5, 20, 2),
  starter("Large", "Many sites, or a busy one", 400, 4096, 400, 100, 25, 100, 50, 20, 50, 10),
];
