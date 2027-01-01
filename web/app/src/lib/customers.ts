// SPDX-License-Identifier: AGPL-3.0-only

import { type Timestamp, timestampDate } from "@bufbuild/protobuf/wkt";
import type { Account, Customer, CustomerGlance, Money } from "@innkeeper/api";
import type { BadgeTone } from "@innkeeper/ui";
import { calendarDay, capital, dayIn, inWords } from "./format.ts";
import { moneyText } from "./money.ts";

/** A customer among many, with what is to say of them at a glance. That comes a little later than the names. */
export interface Row {
  customer: Customer;
  glance?: CustomerGlance;
}

export const rowsOf = (customers: readonly Customer[], glances: readonly CustomerGlance[] = []) => {
  const by = new Map(glances.map((g) => [g.customerId, g]));
  return customers.map((customer): Row => ({ customer, glance: by.get(customer.id) }));
};

const list = (parts: readonly string[]) =>
  parts.length < 2
    ? (parts[0] ?? "")
    : `${parts.slice(0, -1).join(", ")} and ${parts[parts.length - 1]}`;

/** What they have, in a few words, such as "Medium, and two domains". */
export function hasWhat(
  g: Pick<CustomerGlance, "plans" | "domains" | "projects"> | undefined,
): string {
  if (!g) return "";
  const domains =
    g.domains === 0
      ? ""
      : g.domains === 1
        ? "a domain"
        : `${inWords(g.domains).toLowerCase()} domains`;
  const plans =
    list(g.plans) ||
    (g.projects > 0
      ? g.projects === 1
        ? "A project without a plan"
        : `${inWords(g.projects)} projects without a plan`
      : "");
  if (!plans) return domains ? capital(domains) : "Nothing yet";
  return domains ? `${plans}, and ${domains}` : plans;
}

/** Each currency for itself. */
export const sums = (all: readonly Money[]) => all.map((m) => moneyText(m)).join(", ");

/** The same as a number, for sorting only: two currencies are no sum. */
const size = (all: readonly Money[] = []) =>
  all.reduce((n, m) => n + Number(m.units) / 10 ** (m.decimals || 2), 0);

/** Nothing of theirs runs. */
export const standsStill = (g: CustomerGlance | undefined) =>
  !!g && g.projects > 0 && g.suspended === g.projects;

export const isNew = (c: Pick<Customer, "newUntil" | "createdAt">, now = new Date()) =>
  !!c.newUntil ||
  (!!c.createdAt && now.getTime() - timestampDate(c.createdAt).getTime() < 30 * 86_400_000);

const daysLate = (since: Timestamp, now: Date) =>
  Math.max(1, Math.round((now.getTime() - timestampDate(since).getTime()) / 86_400_000));

/** What is most pressing with a customer. What waits for whoever looks is lit, and nothing else is. */
export function pressing(
  { customer, glance: g }: Row,
  now = new Date(),
): { label: string; tone: BadgeTone } | undefined {
  if (g?.down) {
    return {
      label: g.down === 1 ? "A site does not work" : `${inWords(g.down)} sites do not work`,
      tone: "lamp",
    };
  }
  if (g?.waiting) return { label: "Waits for an answer", tone: "lamp" };
  if (standsStill(g)) return { label: "Stands still", tone: "danger" };
  if (g?.suspended) return { label: "A project stands still", tone: "danger" };
  if (g?.lateSince && g.owed.length > 0) {
    const days = daysLate(g.lateSince, now);
    return {
      label: `${sums(g.owed)}, ${days === 1 ? "a day" : `${days} days`} late`,
      tone: "danger",
    };
  }
  if (isNew(customer, now)) return { label: "New", tone: "neutral" };
  return undefined;
}

/** How pressing it is, for the order of a list: those that wait come first. */
function rank({ glance: g }: Row): number {
  if (g?.down) return 0;
  if (g?.waiting) return 1;
  if (g?.suspended) return 2;
  if (g?.lateSince) return 3;
  return 4;
}

export type Which = "all" | "new" | "owe" | "still";

export function isOne(row: Row, which: Which, now = new Date()): boolean {
  switch (which) {
    case "new":
      return isNew(row.customer, now);
    case "owe":
      return (row.glance?.owed.length ?? 0) > 0;
    case "still":
      return (row.glance?.suspended ?? 0) > 0;
    default:
      return true;
  }
}

export type By = "pressing" | "name" | "pays" | "sites" | "since";

const byName = (a: Row, b: Row) => a.customer.name.localeCompare(b.customer.name);
const since = (r: Row) => Number(r.customer.createdAt?.seconds ?? 0n);

/** How a column is sorted at first: the largest and the newest first, and names from A. */
const orders: Record<By, (a: Row, b: Row) => number> = {
  pressing: (a, b) => rank(a) - rank(b),
  name: byName,
  pays: (a, b) => size(b.glance?.monthly) - size(a.glance?.monthly),
  sites: (a, b) => (b.glance?.sites ?? 0) - (a.glance?.sites ?? 0),
  since: (a, b) => since(b) - since(a),
};

export function sorted(rows: readonly Row[], by: By, turned = false): Row[] {
  const order = orders[by];
  return rows.toSorted((a, b) => (turned ? order(b, a) : order(a, b)) || byName(a, b));
}

const midnight = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();

/** Since when somebody is a customer: the day for a new one, and the month for others. */
export function sinceWhen(at: Timestamp | undefined, now = new Date()): string {
  if (!at) return "";
  const day = timestampDate(at);
  const days = Math.round((midnight(now) - midnight(day)) / 86_400_000);
  if (days <= 0) return "Today";
  if (days === 1) return "Yesterday";
  if (days < 60) return dayIn(day, now);
  return day.toLocaleDateString(undefined, { month: "long", year: "numeric" });
}

/** All of them in a sentence, such as "214. Together, they pay €6,480.00 a month." */
export function together(n: number, monthly: readonly Money[]): string {
  if (n === 0) return "";
  const how = `${inWords(n)}.`;
  return monthly.length > 0 ? `${how} Together, they pay ${sums(monthly)} a month.` : how;
}

/** What is added up of all of them, for each currency. */
export function addUp(all: readonly (readonly Money[])[]): Money[] {
  const out = new Map<string, Money>();
  for (const m of all.flat()) {
    const was = out.get(m.currency);
    out.set(m.currency, was ? { ...was, units: was.units + m.units } : m);
  }
  return [...out.values()];
}

/** A name for a first project, out of that of a customer: small letters and digits, as the server wants them. */
export function projectNameFor(name: string): string {
  const plain = name
    .normalize("NFKD")
    .replaceAll("ß", "ss")
    .toLowerCase()
    .replace(/[^a-z0-9]/g, "")
    .replace(/^[0-9]+/, "")
    .slice(0, 16);
  return plain.length >= 3 ? plain : "";
}

/** Who decides at a customer, in a few words. */
export const whoDecides = (c: Pick<Customer, "owners">) =>
  c.owners.length === 0
    ? "Nobody has accepted the invitation yet."
    : `${list(c.owners)} ${c.owners.length === 1 ? "decides" : "decide"} there.`;

/** Where a project stands, and how large it is. */
export const planOf = (a: Pick<Account, "planName">) => a.planName || "Limits of its own";

/** When something is billed next, or ends. */
export const onDay = (at: Timestamp | undefined) => (at ? calendarDay(at) : "");
