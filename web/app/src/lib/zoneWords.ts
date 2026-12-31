// SPDX-License-Identifier: AGPL-3.0-only

import type { SiteElsewhere, SiteRecord } from "@innkeeper/api";
import { capital } from "./format.ts";
import { fullName, missingIn, type Row, shownData, type ZoneRecord } from "./zones.ts";

/** A name of a domain, or something that others look up there, and where it leads: in words (ADR-0082). */
export interface WordLine {
  key: string;
  /** Such as "shop.example.com", or "Mail to @example.com". */
  what: string;
  /** Such as the site's name, or "Another server, 203.0.113.80". */
  leads: string;
  /** The record behind it that somebody has made, which can be changed. None for what we keep ourselves. */
  row?: Row;
  /** One of the sites here waits for that name, which leads elsewhere. As the record has the name. */
  waits?: string;
}

export interface WordGroup {
  name: "Websites" | "Mail" | "Yours";
  lines: WordLine[];
}

/** Whose servers these are, by the end of their names. */
const providers: [ends: string, name: string][] = [
  ["google.com", "Google"],
  ["googlemail.com", "Google"],
  ["mail.protection.outlook.com", "Microsoft"],
  ["protection.outlook.com", "Microsoft"],
  ["outlook.com", "Microsoft"],
  ["mcsv.net", "Mailchimp"],
  ["mandrillapp.com", "Mailchimp"],
  ["sendgrid.net", "SendGrid"],
  ["mailgun.org", "Mailgun"],
  ["amazonses.com", "Amazon"],
  ["sendinblue.com", "Brevo"],
  ["brevo.com", "Brevo"],
  ["mailjet.com", "Mailjet"],
  ["hubspotemail.net", "HubSpot"],
  ["zoho.com", "Zoho"],
  ["zoho.eu", "Zoho"],
  ["protonmail.ch", "Proton"],
  ["messagingengine.com", "Fastmail"],
  ["icloud.com", "Apple"],
  ["rapidmail.de", "rapidmail"],
  ["cleverreach.com", "CleverReach"],
  ["shopify.com", "Shopify"],
  ["myshopify.com", "Shopify"],
  ["squarespace.com", "Squarespace"],
  ["wixdns.net", "Wix"],
  ["github.io", "GitHub"],
  ["netlify.app", "Netlify"],
  ["vercel-dns.com", "Vercel"],
];

const bare = (host: string) => host.trim().toLowerCase().replace(/\.$/, "");

/** Whose a server is, or its name if nobody knows. */
export function providerOf(host: string): string {
  const name = bare(host);
  return providers.find(([end]) => name === end || name.endsWith(`.${end}`))?.[1] ?? name;
}

/** Texts with which a service sees whose a domain is, by how they begin. */
const proofs: [begins: RegExp, whose: string][] = [
  [/^google-site-verification=/i, "Google"],
  [/^MS=/i, "Microsoft"],
  [/^facebook-domain-verification=/i, "Facebook"],
  [/^apple-domain-verification=/i, "Apple"],
  [/^stripe-verification=/i, "Stripe"],
  [/^atlassian-domain-verification=/i, "Atlassian"],
  [/^pinterest-site-verification=/i, "Pinterest"],
  [/^yandex-verification:/i, "Yandex"],
];

const list = (all: string[]) =>
  all.length < 2 ? (all[0] ?? "") : `${all.slice(0, -1).join(", ")} and ${all.at(-1)}`;

const isSpf = (r: ZoneRecord) => r.type === "TXT" && /^v=spf1( |$)/i.test(r.data);
const isDkim = (r: ZoneRecord) => /(^|\.)_domainkey$/.test(r.name);
const isDmarc = (r: ZoneRecord) => /^_dmarc(\.|$)/.test(r.name) && r.type === "TXT";

/** Who may send in a domain's name, as its SPF record says. ours are the servers of this installation. */
export function sendersOf(spf: string, ours: string[]): string {
  const who: string[] = [];
  const known = new Set(ours.map(bare));
  for (const part of spf.split(/\s+/).slice(1)) {
    const [, sign = "+", kind = "", value = ""] =
      /^([+?~-]?)(a|mx|include|ip4|ip6|exists|redirect)(?:[:=](.*))?$/i.exec(part) ?? [];
    if (!kind || sign === "-" || sign === "~") continue;
    const host = bare(value.replace(/\/\d+$/, ""));
    if (kind.toLowerCase() === "mx" && !value) who.push("whoever takes its mail");
    else if (kind.toLowerCase() === "a" && !value) who.push("the server of its site");
    else who.push(known.has(host) ? "This server" : providerOf(value));
  }
  if (who.length === 0) return "Nobody";
  // This server first, and each of them once.
  const each = [...new Set(who)].sort(
    (a, b) => Number(b === "This server") - Number(a === "This server"),
  );
  return capital(list(each));
}

const fakes: Record<string, string> = {
  reject: "Others are asked to refuse them",
  quarantine: "Others are asked to put them into Junk",
  none: "Others only report them",
};

/** What a record says, for whoever does not know its type. */
function ownLeads(r: ZoneRecord): string {
  const data = shownData(r);
  switch (r.type) {
    case "A":
    case "AAAA":
      return `Another server, ${data}`;
    case "CNAME": {
      const whose = providerOf(data);
      return whose === bare(data) ? `The same as ${data}` : `${whose}, ${data}`;
    }
    case "NS":
      return `Its DNS is at ${data}`;
    case "CAA":
      return `Certificates: ${data.replace(/^\d+ /, "")}`;
    default:
      return data;
  }
}

function ownWhat(domain: string, r: ZoneRecord): string {
  if (r.type === "TXT") {
    const whose = proofs.find(([begins]) => begins.test(r.data))?.[1];
    if (whose) return `A proof for ${whose}`;
    return r.name === "@" ? "A text" : `A text at ${fullName(domain, r.name)}`;
  }
  if (r.type === "CAA") return "Who may issue certificates";
  return fullName(domain, r.name);
}

/** The records of a domain in words: its websites, its mail, and what somebody has added. */
export function inWordsOf(
  domain: string,
  {
    rows,
    siteRecords,
    mailRecords,
    elsewhere,
  }: {
    /** What somebody has made, with what they have changed and not saved yet. */
    rows: Row[];
    siteRecords: SiteRecord[];
    mailRecords: ZoneRecord[];
    elsewhere: SiteElsewhere[];
  },
): WordGroup[] {
  const websites: WordLine[] = [];
  const mail: WordLine[] = [];
  const yours: WordLine[] = [];
  const left = rows.filter((r) => !r.removed);

  // A site has an address of each kind, and is one line.
  const names = new Map<string, string>();
  for (const s of siteRecords) {
    if (s.record) names.set(s.record.name, s.site || "A site of somebody else");
  }
  for (const [name, site] of names) {
    websites.push({ key: `site ${name}`, what: fullName(domain, name), leads: site });
  }

  // The servers of this installation, by what we enter for mail ourselves.
  const mx = (all: ZoneRecord[]) =>
    all.filter((r) => r.type === "MX").map((r) => bare(r.data.split(" ").at(-1) ?? ""));
  const ours = mx(mailRecords);
  for (const r of mailRecords) {
    if (r.type === "MX") {
      const at = r.name === "@" ? domain : fullName(domain, r.name);
      mail.push({ key: `mx ${r.name}`, what: `Mail to @${at}`, leads: "Your mailboxes here" });
    } else if (isSpf(r)) {
      const at = r.name === "@" ? "" : ` of ${fullName(domain, r.name)}`;
      mail.push({
        key: `spf ${r.name}`,
        what: `Who may send in the name${at || " of the domain"}`,
        leads: sendersOf(r.data, ours),
      });
    } else if (/^webmail(\.|$)/.test(r.name)) {
      mail.push({
        key: `webmail ${r.name}`,
        what: fullName(domain, r.name),
        leads: "Reading mail in the browser",
      });
    } else if (isDkim(r)) {
      mail.push({
        key: `dkim ${r.name}`,
        what: "Your signature",
        leads: "Others see by it that a message is from you",
      });
    } else if (isDmarc(r)) {
      mail.push({
        key: `dmarc ${r.name}`,
        what: "Fakes in your name",
        leads: fakes[/;\s*p=(\w+)/i.exec(r.data)?.[1]?.toLowerCase() ?? ""] ?? shownData(r),
      });
    }
  }

  const waiting = new Map(elsewhere.map((e) => [e.name, e.site]));
  const servers = new Map<string, { hosts: string[]; row: Row }>();
  for (const row of left) {
    const r = row.record;
    const line = { key: row.key, row };
    if (r.type === "MX") {
      const host = bare(r.data.split(" ").at(-1) ?? "");
      const was = servers.get(r.name);
      if (was) was.hosts.push(host);
      else servers.set(r.name, { hosts: [host], row });
    } else if (isSpf(r)) {
      mail.push({
        ...line,
        what: "Who may send in the name of the domain",
        leads: sendersOf(r.data, ours),
      });
    } else if (isDkim(r)) {
      mail.push({
        ...line,
        what: `A signature, ${r.name.replace(/\._domainkey$/, "")}`,
        leads: r.type === "CNAME" ? providerOf(r.data) : "Others see by it who has sent a message",
      });
    } else if (isDmarc(r)) {
      mail.push({
        ...line,
        what: "Fakes in your name",
        leads: fakes[/;\s*p=(\w+)/i.exec(r.data)?.[1]?.toLowerCase() ?? ""] ?? shownData(r),
      });
    } else {
      const site = ["A", "AAAA", "CNAME"].includes(r.type) ? waiting.get(r.name) : undefined;
      yours.push({
        ...line,
        what: ownWhat(domain, r),
        leads: ownLeads(r),
        ...(site && { waits: site }),
      });
    }
  }
  for (const [name, { hosts, row }] of servers) {
    const whose = [...new Set(hosts.filter(Boolean).map(providerOf))];
    const at = name === "@" ? domain : fullName(domain, name);
    mail.unshift({
      key: row.key,
      row,
      what: `Mail to @${at}`,
      // "0 ." says that there is none.
      leads: whose.length === 0 ? "Nobody: it takes no mail" : list(whose),
    });
  }
  const groups: WordGroup[] = [
    { name: "Websites", lines: websites },
    { name: "Mail", lines: mail },
    { name: "Yours", lines: yours },
  ];
  return groups.filter((g) => g.lines.length > 0);
}

const isMx = (r: ZoneRecord) => r.type === "MX";

/** What a record is about, in the words of the list. */
function about(domain: string, r: ZoneRecord): string {
  if (isMx(r)) return `mail to @${r.name === "@" ? domain : fullName(domain, r.name)}`;
  if (isSpf(r)) return "who may send in its name";
  if (isDkim(r)) return "a signature for its mail";
  if (isDmarc(r)) return "what becomes of fakes";
  const what = ownWhat(domain, r);
  return /^(A |Who )/.test(what) ? `${what.charAt(0).toLowerCase()}${what.slice(1)}` : what;
}

/**
 * What somebody did with a version of a domain's records, in a few words, such as "till.example.com added". Without
 * the records of it and of the one before, it says how many were changed.
 */
export function whatChanged(
  domain: string,
  v: { number: number; of: number; added: number; removed: number; records: number },
  now: ZoneRecord[] | undefined,
  before: ZoneRecord[] | undefined,
): string {
  if (v.of) return `Version ${v.of} brought back`;
  if (v.number === 1)
    return v.records === 1 ? "Began with one record" : `Began with ${v.records} records`;
  if (now && before) {
    const names = (all: ZoneRecord[]) => [...new Set(all.map((r) => about(domain, r)))];
    const added = names(missingIn(before, now));
    const gone = names(missingIn(now, before));
    const [one] = added;
    const [other] = gone;
    if (added.length + gone.length === 0) return "How long others keep something";
    // A name in a sentence stays small: it is an address.
    const said = (text: string) => (/^(a |who |what |mail )/.test(text) ? capital(text) : text);
    if (one && added.length === 1 && gone.length === 0) return `${said(one)} added`;
    if (other && gone.length === 1 && added.length === 0) return `${said(other)} taken away`;
    if (one && added.length === 1 && gone.length === 1 && one === other) {
      return `${said(one)} changed`;
    }
  }
  const n = Math.max(v.added, v.removed);
  return n === 1 ? "One record changed" : `${n} records changed`;
}
