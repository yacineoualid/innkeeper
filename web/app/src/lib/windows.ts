// SPDX-License-Identifier: AGPL-3.0-only

import {
  DomainFree,
  type FoundDomain,
  type FoundDomains,
  LimitKind,
  type ListMailResponse,
  MailRecordPurpose,
  MailRecordState,
  type ProjectLimit,
  type Site,
} from "@innkeeper/api";
import { mailPorts } from "./mail.ts";

/** What gets a small window over the page on which one is (ADR-0081). */
export type Adding =
  | { what: "mailbox"; projectId: string; domain?: string; name?: string }
  | { what: "domain"; projectId: string; name?: string }
  | { what: "database"; projectId: string; name?: string };

/** A domain under which there can be mailboxes: one with mail here, or one that gets it with the first of them. */
export interface MailPlace {
  name: string;
  /** The mail domain's id, if it has mail here. */
  id?: string;
}

const isUnder = (name: string, domain: string) => name === domain || name.endsWith(`.${domain}`);

/** The domains of a project for its mail: those that have it, then those whose DNS is here, then those of its sites. */
export function mailPlaces(
  mail: Pick<ListMailResponse, "domains"> | undefined,
  zones: string[],
  sites: Pick<Site, "domains">[],
): MailPlace[] {
  const all: MailPlace[] = (mail?.domains ?? []).map((d) => ({ name: d.name, id: d.id }));
  for (const name of zones) {
    if (!all.some((p) => p.name === name)) all.push({ name });
  }
  for (const site of sites) {
    for (const d of site.domains) {
      const name = d.name.replace(/^www\./, "");
      // Whoever has example.com wants no mail under shop.example.com.
      if (!name.startsWith("*") && !all.some((p) => isUnder(name, p.name))) all.push({ name });
    }
  }
  return all;
}

/** That of them to which a name belongs, such as example.com for shop.example.com. */
export const placeOf = (places: MailPlace[], name: string | undefined) =>
  name ? places.find((p) => isUnder(name.replace(/^www\./, ""), p.name)) : undefined;

/** What somebody types for a mailbox, as its name, and the domain if they typed the whole address. */
export function readMailbox(typed: string): { name: string; domain?: string } {
  const [name = "", domain] = typed.trim().toLowerCase().replace(/\s+/g, ".").split("@", 2);
  return { name, ...(domain && { domain }) };
}

/** The form that a mailbox's name has on the server (post.CheckName). */
export const mailboxForm = /^[a-z0-9]+(['._-]+[a-z0-9]+)*$/;

/** The name of a database or its user as it can be, of what somebody types: words with a line between them. */
export function readDatabaseName(typed: string): string {
  return typed
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "_")
    .replace(/^[^a-z]+/, "")
    .slice(0, 32);
}

/** How much of something a plan has room for, if it counts it. */
export function roomFor(limits: ProjectLimit[] | undefined, kind: LimitKind) {
  const l = limits?.find((x) => x.kind === kind);
  if (l?.most === undefined) return undefined;
  const used = Number(l.used ?? 0n);
  return { most: Number(l.most), used, full: used >= Number(l.most) };
}

const numbers = ["no", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine"];
const inWords = (n: number) => numbers[n] ?? String(n);

const things: Partial<Record<LimitKind, [one: string, more: string]>> = {
  [LimitKind.SITES]: ["site", "sites"],
  [LimitKind.MAILBOXES]: ["mailbox", "mailboxes"],
  [LimitKind.DATABASES]: ["database", "databases"],
};

/** "Your plan has room for five mailboxes, and all five are there." */
export function fullOf(
  kind: LimitKind,
  room: { most: number; used: number },
  plan = "Your plan",
): string {
  const [one, more] = things[kind] ?? ["thing", "things"];
  if (room.most === 0) return `${plan} has no room for ${more}.`;
  if (room.most === 1 && room.used === 1) {
    return `${plan} has room for one ${one}, and that is there.`;
  }
  const n = `${plan} has room for ${inWords(room.most)} ${room.most === 1 ? one : more}`;
  if (room.used > room.most) return `${n}, and ${inWords(room.used)} are there.`;
  return `${n}, and ${room.most === 2 ? "both" : `all ${inWords(room.most)}`} are there.`;
}

type MailLine = { purpose: MailRecordPurpose; state: MailRecordState; byItself: boolean };

/** Whether others find a page of a domain's mail: the settings for programs, or the webmail. */
export function mailPageThere(
  records: MailLine[] | undefined,
  purpose: MailRecordPurpose,
): boolean {
  return !!records?.some((r) => r.purpose === purpose && r.state === MailRecordState.THERE);
}

/** Whether mail for a domain comes here, gets here by itself, goes elsewhere, or nowhere. */
export function whereMailGoes(
  records: (MailLine & { found: string[]; inTheWay: string[] })[] | undefined,
): "here" | "soon" | "elsewhere" | "nowhere" | undefined {
  const mx = records?.find((r) => r.purpose === MailRecordPurpose.MX);
  if (!mx || mx.state === MailRecordState.UNSPECIFIED) return undefined;
  if (mx.state === MailRecordState.THERE) return "here";
  if (mx.byItself && mx.inTheWay.length === 0) return "soon";
  return mx.found.length > 0 || mx.inTheWay.length > 0 ? "elsewhere" : "nowhere";
}

/** All that somebody needs for a mailbox, as a text to hand on. */
export function handOnMailbox({
  address,
  password,
  server,
  phonePage,
  webmail,
}: {
  address: string;
  /** Without it, whoever hands it on has chosen one themselves. */
  password?: string;
  server: string;
  phonePage?: string;
  webmail?: string;
}): string {
  return [
    `The mailbox ${address}`,
    "",
    `Address: ${address}`,
    ...(password ? [`Password: ${password}`] : []),
    "",
    ...(webmail ? [`In a browser: ${webmail}`] : []),
    ...(phonePage ? [`On an iPhone, iPad or Mac: ${phonePage}`] : []),
    "In a mail program: enter the address and the password. If it asks for more:",
    `Incoming mail (IMAP): ${server}, port ${mailPorts.imap}, SSL/TLS`,
    `Outgoing mail (SMTP): ${server}, port ${mailPorts.sending}, SSL/TLS`,
    "The user name is the whole address.",
    "",
  ].join("\n");
}

/** The page with a mailbox's settings, for iPhones, iPads and Macs, with its address in it already. */
export function phonePage(address: string): string {
  const domain = address.split("@")[1] ?? "";
  return `https://autoconfig.${domain}/?address=${encodeURIComponent(address)}`;
}

/** What somebody typed for a domain: a name with an ending is asked about, and one without only looked for. */
export function readDomain(typed: string): string {
  return (
    typed
      .trim()
      .toLowerCase()
      .replace(/^[a-z]+:\/\//, "")
      .split(/[/?#\s]/)[0]
      ?.replace(/^www\./, "")
      .replace(/\.+$/, "") ?? ""
  );
}

/** What was found out about a domain that somebody typed. */
export function domainFound(
  name: string,
  found: Pick<FoundDomains, "label" | "domains"> | undefined,
): { exact?: FoundDomain; others: FoundDomain[] } {
  const free = (found?.domains ?? []).filter((d) => d.free === DomainFree.YES);
  // The server writes umlauts in another way, and puts what was typed first.
  const ending = name.slice(name.indexOf(".") + 1);
  const first = found?.domains[0];
  const exact =
    found?.domains.find((d) => d.name === name) ??
    (name.includes(".") && first?.name === `${found?.label}.${ending}` ? first : undefined);
  return { exact, others: free.filter((d) => d !== exact).slice(0, 3) };
}
