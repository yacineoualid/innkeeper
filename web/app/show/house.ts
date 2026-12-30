// SPDX-License-Identifier: AGPL-3.0-only

import { type Timestamp, timestampFromMs } from "@bufbuild/protobuf/wkt";
import { LimitKind } from "@innkeeper/api";

/**
 * The people and firms of the show house. All of them are made up, and their domains end in
 * .example, which nobody can have.
 */

export const minute = 60_000;
export const hour = 60 * minute;
export const day = 24 * hour;
export const MB = 1024n * 1024n;
export const GB = 1024n * MB;

/** A moment that long ago; a negative number is still to come. */
export const ago = (ms: number): Timestamp => timestampFromMs(Date.now() - ms);

/** Last night at 02:14, and so many nights before. */
export function night(back = 0): Timestamp {
  const at = new Date();
  at.setHours(2, 14, 0, 0);
  return timestampFromMs(at.getTime() - back * day);
}

/** Midnight in UTC, so many days from today, as the days of bills are. */
export function dayIn(days: number): Timestamp {
  const now = new Date();
  return timestampFromMs(
    Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate() + days),
  );
}

/** The first of a month in UTC, so many months back. */
export function monthBack(months: number): Timestamp {
  const now = new Date();
  return timestampFromMs(Date.UTC(now.getUTCFullYear(), now.getUTCMonth() - months, 1));
}

export const euro = (cents: number) => ({ units: BigInt(cents), currency: "EUR" });

/** What VAT is in it, at 19%. */
export function withTax(gross: number) {
  const net = Math.round(gross / 1.19);
  return { net: euro(net), tax: euro(gross - net), gross: euro(gross) };
}

/**
 * A line that goes up and down without chance, so that a picture of a page is the same each time:
 * about middle, and at most that much more or less.
 */
export const wave = (i: number, middle: number, swing: number) =>
  middle +
  swing * (0.6 * Math.sin(i / 3.1) + 0.3 * Math.sin(i / 1.3 + 1) + 0.1 * Math.sin(i * 2.7));

export interface PlanOfHouse {
  id: string;
  name: string;
  month: number;
  description: string;
  gb: number;
  sites: number;
  mailboxes: number;
  memory: number;
  cpu: number;
}

export const plans: PlanOfHouse[] = [
  {
    id: "small",
    name: "Small",
    month: 600,
    description: "One website and its mail.",
    gb: 10,
    sites: 1,
    mailboxes: 5,
    memory: 1,
    cpu: 100,
  },
  {
    id: "medium",
    name: "Medium",
    month: 1200,
    description: "Several websites, or a shop.",
    gb: 20,
    sites: 5,
    mailboxes: 10,
    memory: 2,
    cpu: 200,
  },
  {
    id: "large",
    name: "Large",
    month: 2400,
    description: "For those who look after many.",
    gb: 80,
    sites: 25,
    mailboxes: 100,
    memory: 4,
    cpu: 400,
  },
];

export const planOf = (id: string) => plans.find((p) => p.id === id) ?? (plans[0] as PlanOfHouse);

export const limitsOf = (p: PlanOfHouse) => [
  { kind: LimitKind.CPU, most: BigInt(p.cpu) },
  { kind: LimitKind.MEMORY, most: BigInt(p.memory) * GB },
  { kind: LimitKind.PROCESSES, most: 200n },
  { kind: LimitKind.DISK_SPACE, most: BigInt(p.gb) * GB },
  { kind: LimitKind.SITES, most: BigInt(p.sites) },
  { kind: LimitKind.MAILBOXES, most: BigInt(p.mailboxes) },
];

export interface CustomerOfHouse {
  id: string;
  name: string;
  owner: string;
  email: string;
  plan: string;
  project: string;
  server: string;
  days: number;
  usedMb: number;
}

const people: [string, string, string, string, number, number][] = [
  ["Annas Tulips", "Anna Berg", "medium", "fra-1", 1020, 4200],
  ["Café Lumen", "Luca Conti", "small", "fra-1", 590, 1900],
  ["Bikes of Westend", "Ines Vogel", "medium", "fra-2", 1, 6100],
  ["Studio Kern", "Sofia Kern", "large", "hel-1", 3, 22400],
  ["Atelier Nova", "Nora Lind", "small", "fra-2", 0, 40],
  ["Praxis Dr. Vogt", "Miriam Vogt", "small", "fra-1", 1290, 800],
  ["Harbour Books", "Tom Ashby", "medium", "fra-1", 870, 9800],
  ["Kita Sonnenhof", "Petra Wolf", "small", "hel-1", 720, 2600],
  ["Olive and Salt", "Elena Rossi", "medium", "fra-2", 640, 7300],
  ["Fahrschule Weber", "Jan Weber", "small", "fra-2", 510, 700],
  ["Northside Yoga", "Maya Olsen", "small", "hel-1", 402, 1500],
  ["Tischlerei Brandt", "Karl Brandt", "small", "fra-1", 365, 3100],
  ["Lab Forty", "Sam Carter", "large", "fra-2", 288, 41200],
  ["Weingut Hall", "Lena Hall", "medium", "fra-1", 233, 11900],
  ["Paper Moon", "Ida Holm", "medium", "hel-1", 171, 5600],
  ["Radio Quer", "Emil Stein", "large", "fra-2", 96, 63800],
];

/** Lower case, with hyphens, and nothing that a user name or a domain could not have. */
export const slug = (name: string) =>
  name
    .toLowerCase()
    .replace(/[éè]/g, "e")
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-|-$/g, "");

export const customers: CustomerOfHouse[] = people.map(([name, owner, plan, server, days, mb]) => {
  const id = slug(name);
  const first = owner.split(" ")[0]?.toLowerCase() ?? "";
  return {
    id,
    name,
    owner,
    email: `${first}@${id}.example`,
    plan,
    project: id,
    server,
    days,
    usedMb: mb,
  };
});

export const servers = [
  { id: "fra-1", address: "203.0.113.10", place: "Frankfurt", cpus: 16, memory: 64, disk: 1800 },
  { id: "fra-2", address: "203.0.113.11", place: "Frankfurt", cpus: 16, memory: 64, disk: 900 },
  { id: "hel-1", address: "203.0.113.20", place: "Helsinki", cpus: 8, memory: 32, disk: 900 },
];

/** How busy each server is: processor, memory and disk, in hundredths. */
export const busy: Record<string, [number, number, number]> = {
  "fra-1": [34, 58, 61],
  "fra-2": [41, 66, 88],
  "hel-1": [18, 39, 34],
};
