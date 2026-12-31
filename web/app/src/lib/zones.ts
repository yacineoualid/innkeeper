// SPDX-License-Identifier: AGPL-3.0-only

import { ConnectError } from "@connectrpc/connect";
import { DnssecState, RecordProblemsSchema, type Zone, ZoneState, ZoneUse } from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";

/** A record of a zone, as the API has it (ADR-0036). */
export interface ZoneRecord {
  /** Relative to the domain, "@" for the domain itself. */
  name: string;
  type: string;
  /** In seconds. */
  ttl: number;
  /** As in zone files; a TXT record's is the plain text. */
  data: string;
}

/** A field of a type's form. */
export interface RecordField {
  id: string;
  label: string;
  hint?: string;
  /** What it begins with in a new record. */
  start?: string;
  number?: boolean;
  /** Choices, for a drop-down list. */
  options?: { value: string; label: string }[];
  /** A long text. */
  long?: boolean;
}

export interface RecordType {
  type: string;
  /** What it is for, in a few words. */
  about: string;
  fields: RecordField[];
}

const priority = (hint: string): RecordField => ({
  id: "priority",
  label: "Priority",
  hint,
  start: "10",
  number: true,
});

const number = (id: string, label: string, start: string, hint?: string): RecordField => ({
  id,
  label,
  start,
  hint,
  number: true,
});

const service: RecordField[] = [
  number("priority", "Priority", "1", "0 makes it another name for the target."),
  {
    id: "target",
    label: "Target",
    start: ".",
    hint: "A whole name, or a dot for the same name.",
  },
  { id: "settings", label: "Settings", hint: 'Such as alpn="h2,h3".' },
];

/** The types of records, in the order in which people need them. */
export const recordTypes: RecordType[] = [
  {
    type: "A",
    about: "An IPv4 address",
    fields: [{ id: "address", label: "IPv4 address", hint: "Such as 192.0.2.10." }],
  },
  {
    type: "AAAA",
    about: "An IPv6 address",
    fields: [{ id: "address", label: "IPv6 address", hint: "Such as 2001:db8::10." }],
  },
  {
    type: "CNAME",
    about: "Another name for a name",
    fields: [{ id: "target", label: "Leads to", hint: "A whole name, such as shop.example.com." }],
  },
  {
    type: "MX",
    about: "Where mail goes",
    fields: [
      { id: "target", label: "Mail server", hint: "A whole name, such as mail.example.com." },
      priority("The lowest number is tried first."),
    ],
  },
  {
    type: "TXT",
    about: "A text, such as SPF, DKIM, or proof for a service",
    fields: [{ id: "text", label: "Text", hint: "Without quotation marks around it.", long: true }],
  },
  {
    type: "SRV",
    about: "Where a service is",
    fields: [
      { id: "target", label: "Server", hint: "A whole name, such as sip.example.com." },
      number("port", "Port", ""),
      priority("The lowest number is tried first."),
      number("weight", "Weight", "0", "How often it is taken among those with the same priority."),
    ],
  },
  {
    type: "CAA",
    about: "Who may issue certificates",
    fields: [
      {
        id: "tag",
        label: "For",
        start: "issue",
        options: [
          { value: "issue", label: "Certificates" },
          { value: "issuewild", label: "Certificates for all names (*)" },
          { value: "issuemail", label: "Certificates for mail" },
          { value: "iodef", label: "Where to report others" },
        ],
      },
      { id: "value", label: "Value", hint: "Such as letsencrypt.org, or ; for nobody." },
      number("flags", "Flags", "0", "128 if whoever does not know this kind must not issue."),
    ],
  },
  {
    type: "NS",
    about: "Name servers for a part of the domain",
    fields: [{ id: "target", label: "Name server", hint: "A whole name." }],
  },
  {
    type: "TLSA",
    about: "Which certificate a service has (DANE)",
    fields: [
      number("usage", "Usage", "3"),
      number("selector", "Selector", "1"),
      number("matching", "Matching type", "1"),
      { id: "hash", label: "Hash", hint: "Hexadecimal digits.", long: true },
    ],
  },
  {
    type: "SSHFP",
    about: "The key of an SSH server",
    fields: [
      number("algorithm", "Algorithm", "4"),
      number("kind", "Fingerprint type", "2"),
      { id: "hash", label: "Fingerprint", hint: "Hexadecimal digits.", long: true },
    ],
  },
  { type: "HTTPS", about: "How to reach a site", fields: service },
  { type: "SVCB", about: "How to reach a service", fields: service },
];

export function recordType(type: string): RecordType {
  return recordTypes.find((t) => t.type === type) ?? (recordTypes[0] as RecordType);
}

/** The order of a type's fields in a record's data, where it is not the form's. */
const orders: Record<string, string[]> = {
  MX: ["priority", "target"],
  SRV: ["priority", "weight", "port", "target"],
  CAA: ["flags", "tag", "value"],
};

const orderOf = (t: RecordType) => orders[t.type] ?? t.fields.map((f) => f.id);

/** A record's data for people: the dot at the end of whole names says nothing to most. */
export function shownData(r: Pick<ZoneRecord, "type" | "data">): string {
  return ["CNAME", "MX", "SRV", "NS"].includes(r.type) ? r.data.replace(/(\S)\.$/, "$1") : r.data;
}

/** What a new record's form begins with. */
export function emptyFields(type: string): Record<string, string> {
  return Object.fromEntries(recordType(type).fields.map((f) => [f.id, f.start ?? ""]));
}

/** The fields of a record's data, for its form. */
export function readData(type: string, data: string): Record<string, string> {
  const t = recordType(type);
  const order = orderOf(t);
  if (type === "TXT") return { text: data };
  const parts = data.split(" ");
  const out: Record<string, string> = {};
  order.forEach((id, i) => {
    out[id] = (i === order.length - 1 ? parts.slice(i).join(" ") : parts[i]) ?? "";
  });
  if (type === "CAA") out.value = (out.value ?? "").replace(/^"(.*)"$/, "$1");
  if (out.target && out.target !== ".") out.target = out.target.replace(/\.$/, "");
  return out;
}

/** The data of a record from its form's fields. */
export function writeData(type: string, fields: Record<string, string>): string {
  if (type === "TXT") return (fields.text ?? "").trim();
  return orderOf(recordType(type))
    .map((id) => {
      const v = (fields[id] ?? "").trim();
      return type === "CAA" && id === "value" ? `"${v.replaceAll('"', "")}"` : v;
    })
    .join(" ")
    .trim();
}

/**
 * A record's name as it is kept. Whoever types the whole name, as at many other
 * providers, does not mean www.example.com.example.com.
 */
export function cleanName(domain: string, name: string): string {
  const n = name.trim().toLowerCase().replace(/\.$/, "");
  if (n === "" || n === "@" || n === domain) return "@";
  return n.endsWith(`.${domain}`) ? n.slice(0, -domain.length - 1) : n;
}

/** The whole name of a record. */
export function fullName(domain: string, name: string): string {
  return name === "@" || name === "" ? domain : `${name}.${domain}`;
}

export const defaultTtl = 3600;

const ttls: [number, string][] = [
  [60, "1 minute"],
  [300, "5 minutes"],
  [900, "15 minutes"],
  [3600, "1 hour"],
  [14_400, "4 hours"],
  [86_400, "1 day"],
  [604_800, "1 week"],
];

/** For how long others remember a record, for people. */
export function ttlLabel(seconds: number): string {
  const known = ttls.find(([s]) => s === seconds);
  if (known) return known[1];
  if (seconds % 86_400 === 0) return `${seconds / 86_400} days`;
  if (seconds % 3600 === 0) return `${seconds / 3600} hours`;
  if (seconds % 60 === 0) return `${seconds / 60} minutes`;
  return `${seconds} seconds`;
}

/** The choices for a TTL, with the one that a record has. */
export function ttlChoices(current: number): { value: number; label: string }[] {
  const all = new Set([...ttls.map(([s]) => s), current]);
  return [...all].sort((a, b) => a - b).map((s) => ({ value: s, label: ttlLabel(s) }));
}

/** A record in a zone's editor. */
export interface Row {
  key: string;
  record: ZoneRecord;
  /** The record as it is saved; undefined for a new one. */
  saved?: ZoneRecord;
  removed?: boolean;
}

let made = 0;

export function rowsOf(records: ZoneRecord[]): Row[] {
  return records.map((r) => {
    const record = plain(r);
    return { key: `r${++made}`, record, saved: record };
  });
}

export function newRow(record: ZoneRecord): Row {
  return { key: `r${++made}`, record };
}

/** A record without what the API's library adds to it. */
export function plain(r: ZoneRecord): ZoneRecord {
  return { name: r.name, type: r.type, ttl: r.ttl, data: r.data };
}

export function same(a: ZoneRecord, b: ZoneRecord): boolean {
  return a.name === b.name && a.type === b.type && a.ttl === b.ttl && a.data === b.data;
}

/** Whether a record says where a name leads, so that Innkeeper does not. */
export function leadsAway(r: ZoneRecord, name: string): boolean {
  return r.name === name && ["A", "AAAA", "CNAME"].includes(r.type);
}

export type Change = "new" | "changed" | "removed";

export function changeOf(row: Row): Change | undefined {
  if (row.removed) return "removed";
  if (!row.saved) return "new";
  return same(row.record, row.saved) ? undefined : "changed";
}

/**
 * The rows with other records in place of those that a template or a file
 * replaces. What is there already stays as it is.
 */
export function put(rows: Row[], add: ZoneRecord[], replaces: (r: ZoneRecord) => boolean): Row[] {
  const left = [...add];
  const kept = rows.flatMap((row) => {
    const i = left.findIndex(
      (r) => r.name === row.record.name && r.type === row.record.type && r.data === row.record.data,
    );
    if (i >= 0) {
      left.splice(i, 1);
      return [{ ...row, removed: undefined }];
    }
    if (!replaces(row.record)) return [row];
    return row.saved ? [{ ...row, removed: true }] : [];
  });
  return [...kept, ...left.map(newRow)];
}

/** What a set of records has that another lacks. A TTL makes no other record. */
export function missingIn(records: ZoneRecord[], from: ZoneRecord[]): ZoneRecord[] {
  return from.filter(
    (r) => !records.some((o) => o.name === r.name && o.type === r.type && o.data === r.data),
  );
}

/** What is wrong with records, by their place in the request. */
export function recordProblems(error: unknown): Map<number, string> {
  const found =
    error instanceof ConnectError ? error.findDetails(RecordProblemsSchema)[0] : undefined;
  return new Map(found?.problems.map((p) => [p.index, p.message]));
}

const isSpf = (r: ZoneRecord) => r.type === "TXT" && /^v=spf1( |$)/.test(r.data);

/** A set of records for a purpose. */
export interface Template {
  id: string;
  label: string;
  about: string;
  /** What it needs to know. */
  fields: { id: string; label: string; hint: string; optional?: boolean }[];
  records: (fields: Record<string, string>) => ZoneRecord[];
  /** Which records of a zone it replaces. */
  replaces: (r: ZoneRecord) => boolean;
}

const top = (type: string, data: string): ZoneRecord => ({
  name: "@",
  type,
  ttl: defaultTtl,
  data,
});

const whole = (name: string) => `${name.trim().toLowerCase().replace(/\.$/, "")}.`;

/** Mail elsewhere, or none at all (ADR-0036, decision 6). */
export const templates: Template[] = [
  {
    id: "google",
    label: "Mail at Google Workspace",
    about: "Mail for the domain goes to Google, and Google may send in its name.",
    fields: [
      {
        id: "dkim",
        label: "DKIM key",
        hint: "From Google's Admin console, under Apps, Google Workspace, Gmail, Authenticate email. It begins with v=DKIM1. You can add it later.",
        optional: true,
      },
    ],
    records: (f) => [
      top("MX", "1 smtp.google.com."),
      top("TXT", "v=spf1 include:_spf.google.com ~all"),
      ...(f.dkim?.trim() ? [{ ...top("TXT", f.dkim.trim()), name: "google._domainkey" }] : []),
    ],
    replaces: (r) => (r.name === "@" && (r.type === "MX" || isSpf(r))) || nullMail(r),
  },
  {
    id: "microsoft",
    label: "Mail at Microsoft 365",
    about: "Mail for the domain goes to Microsoft, which may send in its name.",
    fields: [
      {
        id: "mx",
        label: "MX name from Microsoft",
        hint: "Microsoft's admin centre shows it for your domain, such as example-com.mail.protection.outlook.com.",
      },
    ],
    records: (f) => [
      top("MX", `0 ${whole(f.mx ?? "")}`),
      top("TXT", "v=spf1 include:spf.protection.outlook.com -all"),
      { ...top("CNAME", "autodiscover.outlook.com."), name: "autodiscover" },
    ],
    replaces: (r) =>
      (r.name === "@" && (r.type === "MX" || isSpf(r))) || r.name === "autodiscover" || nullMail(r),
  },
  {
    id: "none",
    label: "This domain sends no mail",
    about:
      "Tells everybody that mail in this domain's name is forged, and that it takes none. For domains that only have a site, or none.",
    fields: [],
    records: () => [
      top("MX", "0 ."),
      top("TXT", "v=spf1 -all"),
      { ...top("TXT", "v=DMARC1; p=reject; adkim=s; aspf=s"), name: "_dmarc" },
      { ...top("TXT", "v=DKIM1; p="), name: "*._domainkey" },
    ],
    replaces: (r) =>
      (r.name === "@" && (r.type === "MX" || isSpf(r))) ||
      r.name === "_dmarc" ||
      /(^|\.)_domainkey$/.test(r.name),
  },
];

/** The records of a domain without mail, which must go once it has some. */
function nullMail(r: ZoneRecord): boolean {
  return (
    (r.name === "*._domainkey" && r.type === "TXT") ||
    (r.name === "_dmarc" && r.data === "v=DMARC1; p=reject; adkim=s; aspf=s")
  );
}

const states: Record<ZoneState, { label: string; tone: Tone }> = {
  [ZoneState.UNSPECIFIED]: { label: "Unknown", tone: "neutral" },
  [ZoneState.APPLYING]: { label: "Applying", tone: "info" },
  [ZoneState.READY]: { label: "Ready", tone: "success" },
  [ZoneState.FAILED]: { label: "Name server failed", tone: "danger" },
};

/** How far the name servers got with a zone. */
export function describeZoneState(s: ZoneState): { label: string; tone: Tone } {
  return states[s] ?? states[ZoneState.UNSPECIFIED];
}

const uses: Record<ZoneUse, { label: string; tone: Tone }> = {
  [ZoneUse.UNSPECIFIED]: { label: "Being looked at", tone: "neutral" },
  [ZoneUse.NOT_YET]: { label: "Leads elsewhere", tone: "neutral" },
  [ZoneUse.USED]: { label: "Leads here", tone: "success" },
  [ZoneUse.PARTLY]: { label: "Leads here in part", tone: "warning" },
  [ZoneUse.NO_LONGER]: { label: "Leads elsewhere again", tone: "warning" },
};

/** Whether the domain leads here. */
export function describeUse(u: ZoneUse): { label: string; tone: Tone } {
  return uses[u] ?? uses[ZoneUse.UNSPECIFIED];
}

const dnssec: Record<DnssecState, { label: string; tone: Tone }> = {
  [DnssecState.UNSPECIFIED]: { label: "Unknown", tone: "neutral" },
  [DnssecState.OFF]: { label: "Off", tone: "neutral" },
  [DnssecState.WAITING]: { label: "Waits for the registry", tone: "info" },
  [DnssecState.PROTECTED]: { label: "Protected", tone: "success" },
  [DnssecState.WRONG]: { label: "Does not fit", tone: "danger" },
  [DnssecState.LEAVING]: { label: "Being turned off", tone: "info" },
};

/** How far it is with a domain's signatures. */
export function describeDnssec(s: DnssecState): { label: string; tone: Tone } {
  return dnssec[s] ?? dnssec[DnssecState.UNSPECIFIED];
}

/** How soon to ask again: at once while a name server is at work. */
export function zoneRefreshInterval(zones: Pick<Zone, "state" | "use">[]): number | false {
  if (zones.some((z) => z.state === ZoneState.APPLYING)) return 2000;
  if (zones.some((z) => z.use === ZoneUse.UNSPECIFIED)) return 15_000;
  return zones.length > 0 ? 60_000 : false;
}

/** Whether some of a domain's name servers are Cloudflare's, which hides addresses behind its own. */
export function atCloudflare(nameServers: string[]): boolean {
  return nameServers.some((n) => n.endsWith(".ns.cloudflare.com"));
}
