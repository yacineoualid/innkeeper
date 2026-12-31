// SPDX-License-Identifier: AGPL-3.0-only

import {
  type Account,
  DomainRenewal,
  type ListMailResponse,
  type OwnDomain,
  OwnDomainState,
  type Site,
  type Zone,
  ZoneUse,
} from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";
import { formatDate } from "./format.ts";
import { describeUse } from "./zones.ts";

/** A domain of a project, with all that is known of it: its DNS, its contract, and what uses it (ADR-0082). */
export interface DomainRow {
  name: string;
  /** Its DNS is here. */
  zone?: Zone;
  /** It was registered here, as far as somebody may know that. */
  own?: OwnDomain;
  /** The sites under it or one of its names, by their names. */
  sites: string[];
  /** It only leads on to another domain. */
  onTo?: string;
  mailboxes: number;
  /** It has mail here, with or without a mailbox. */
  mail: boolean;
  /** A site here waits for it, as it does not lead here yet. */
  waits?: string;
  /** Neither its DNS nor its contract is here: a site has it, whose page says what to enter elsewhere. */
  site?: Site;
}

export const isUnder = (name: string, domain: string) =>
  name === domain || name.endsWith(`.${domain}`);

/** Those of a customer's that a project shows: what leads there, and what leads to none of their projects. */
const shownHere = (d: OwnDomain, projectId: string) =>
  [OwnDomainState.COMING, OwnDomainState.THERE, OwnDomainState.OUT].includes(d.state) &&
  (!d.leads?.projectId || d.leads.projectId === projectId);

/** The project on whose page a customer finds one that they have registered: where it leads, or any of theirs. */
export function projectOf(
  d: OwnDomain,
  customerId: string,
  projects: Pick<Account, "id" | "customerId">[],
): string | undefined {
  const theirs = projects.filter((p) => p.customerId === customerId);
  return theirs.find((p) => shownHere(d, p.id))?.id;
}

/** How many of a customer's domains lead to other projects of theirs. */
export const elsewhereOf = (own: OwnDomain[], projectId: string) =>
  own.filter((d) => d.leads?.projectId && d.leads.projectId !== projectId).length;

export function domainRows({
  projectId,
  zones,
  own = [],
  sites = [],
  mail,
}: {
  projectId: string;
  zones: Zone[];
  own?: OwnDomain[];
  sites?: Site[];
  mail?: Pick<ListMailResponse, "domains" | "mailboxes">;
}): DomainRow[] {
  const rows: DomainRow[] = zones.map((zone) => ({
    name: zone.name,
    zone,
    sites: [],
    mailboxes: 0,
    mail: false,
  }));
  const add = (row: Partial<DomainRow> & { name: string }) =>
    rows.push({ sites: [], mailboxes: 0, mail: false, ...row });
  for (const d of own) {
    if (!shownHere(d, projectId)) continue;
    const there = rows.find((r) => r.name === d.name);
    if (there) there.own = d;
    else add({ name: d.name, own: d });
  }
  const over = (name: string) =>
    rows
      .filter((r) => isUnder(name, r.name))
      // The closest of them, if one is within another.
      .sort((a, b) => b.name.length - a.name.length)[0];
  for (const site of sites) {
    for (const d of site.domains) {
      const name = d.name.replace(/^(\*|www)\./, "");
      if (!over(name)) add({ name, site });
    }
  }
  for (const d of mail?.domains ?? []) if (!over(d.name)) add({ name: d.name });
  for (const site of sites) {
    for (const d of site.domains) {
      const row = over(d.name.replace(/^\*\./, ""));
      if (!row) continue;
      if (d.redirectTo && !isUnder(d.redirectTo, row.name)) row.onTo ??= d.redirectTo;
      else if (!row.sites.includes(site.name)) row.sites.push(site.name);
      // Whoever has a certificate for it was found there.
      if (d.primary && !d.certificateNotAfter && (row.zone ? !d.zoneUsed : !!row.site)) {
        row.waits ??= site.name;
      }
    }
  }
  for (const row of rows) if (row.sites.length > 0) row.onTo = undefined;
  for (const d of mail?.domains ?? []) {
    const row = over(d.name);
    if (!row) continue;
    row.mail = true;
    row.mailboxes += (mail?.mailboxes ?? []).filter((m) => m.domainId === d.id).length;
  }
  return rows.sort((a, b) => a.name.localeCompare(b.name));
}

/** Whether a domain leads here, in a word or two. */
export function whereItLeads(row: DomainRow): { label: string; tone: Tone } {
  if (row.zone) return describeUse(row.zone.use);
  if (row.own) {
    return row.own.leads?.projectId
      ? { label: "Leads here", tone: "success" }
      : { label: "Leads elsewhere", tone: "neutral" };
  }
  return row.waits || !row.site
    ? { label: "Leads elsewhere", tone: "neutral" }
    : { label: "Leads here", tone: "success" };
}

/** Until when somebody has it, in a sentence or two. knows says whether they may know of contracts at all. */
export function untilWhen(row: DomainRow, knows: boolean): string {
  const d = row.own;
  if (!d) return knows ? "Registered with another company." : "";
  const day = d.endsAt ? formatDate(d.endsAt) : "";
  if (d.state === OwnDomainState.COMING) return d.move ? "It moves here." : "It is on its way.";
  if (d.state === OwnDomainState.OUT) return `It ran out${day && ` on ${day}`}.`;
  const until = day ? `Yours until ${day}.` : "It is yours.";
  switch (d.renewal) {
    case DomainRenewal.RENEWS:
      return `${until} It renews by itself.`;
    case DomainRenewal.ENDS:
      return `${until} It is not renewed.`;
    case DomainRenewal.UNPAID:
      return `${until} Its next year is not paid yet.`;
    default:
      return until;
  }
}

/** What somebody has to change where they registered it, so that a site here is found: that waits for them. */
export const waitsForThem = (row: DomainRow) =>
  !!row.zone && !row.own && !!row.waits && row.zone.use !== ZoneUse.USED;
