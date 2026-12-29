// SPDX-License-Identifier: AGPL-3.0-only

/** What a column of a list of mailboxes is (ADR-0061, decision 18). */
export type Column =
  | "address"
  | "size"
  | "sizeInMB"
  | "password"
  | "host"
  | "oldUser"
  | "oldPassword"
  | "nothing";

export const columnNames: Record<Column, string> = {
  address: "Address",
  size: "Size in GB",
  sizeInMB: "Size in MB",
  password: "Password",
  host: "Old server",
  oldUser: "User name there",
  oldPassword: "Password there",
  nothing: "Leave it out",
};

/** A list as it was read, before anybody says what its columns are. */
export interface Table {
  /** The names of the columns, if the first line has any. */
  head?: string[];
  rows: string[][];
}

/** The most mailboxes in a list, as the API has it. */
export const mostListed = 1000;

/**
 * Reads lines with commas, semicolons or tabs between their fields. Fields can be in quotes, as
 * spreadsheets write them.
 */
export function readTable(text: string): Table {
  const clean = text.replace(/^\uFEFF/, "");
  const first = clean.split(/\r?\n/).find((l) => l.trim()) ?? "";
  // What stands there most often, outside of quotes.
  const bare = first.replace(/"[^"]*"/g, "");
  const count = (c: string) => bare.split(c).length - 1;
  const between = ["\t", ";", ","].reduce((a, b) => (count(b) > count(a) ? b : a));
  const rows = split(clean, between).filter((r) => r.some(Boolean));
  const width = Math.max(0, ...rows.map((r) => r.length));
  const even = rows.map((r) => [...r, ...Array<string>(width - r.length).fill("")]);
  const [head, ...rest] = even;
  if (head && !head.some((c) => c.includes("@")) && head.some((c) => named(c) !== "nothing")) {
    return { head, rows: rest };
  }
  return { rows: even };
}

function split(text: string, between: string): string[][] {
  const rows: string[][] = [];
  let row: string[] = [];
  let field = "";
  let quoted = false;
  // A field that was in quotes is kept as it is, with its spaces.
  let whole = false;
  const end = () => {
    row.push(whole ? field : field.trim());
    field = "";
    whole = false;
  };
  for (let i = 0; i < text.length; i++) {
    const c = text[i] as string;
    if (quoted) {
      if (c !== '"') field += c;
      else if (text[i + 1] === '"') {
        field += c;
        i++;
      } else quoted = false;
    } else if (c === '"' && !field.trim() && !whole) {
      quoted = true;
      whole = true;
      field = "";
    } else if (c === between) end();
    else if (c === "\n") {
      end();
      rows.push(row);
      row = [];
    } else if (c !== "\r" && !(whole && c === " ")) field += c;
  }
  end();
  rows.push(row);
  return rows;
}

/** What a column is, by its name, also as other panels write them. */
function named(name: string): Column {
  const n = name.toLowerCase();
  const old = /\b(old|there|source|from|imap)\b/.test(n);
  if (/password|passwort|mot de passe/.test(n)) return old ? "oldPassword" : "password";
  if (/\b(server|host|hostname|fetch)\b/.test(n)) return "host";
  if (/\b(user ?name|login|user)\b/.test(n)) return "oldUser";
  if (/quota|size|storage|gr(ö|oe)(ß|ss)e/.test(n)) return /\bgi?b\b/.test(n) ? "size" : "sizeInMB";
  if (/e-?mail|address|mailbox|account|adresse/.test(n)) return "address";
  return "nothing";
}

const sizeLike = /^\d+([.,]\d+)?\s*([kmgt]i?b?)?$/i;
const hostLike = /^([a-z0-9-]+\.)+[a-z]{2,}$/i;

/** What the columns are likely to be: by their names, or by what is in them. */
export function guessColumns(t: Table): Column[] {
  const width = t.rows[0]?.length ?? t.head?.length ?? 0;
  const taken = new Set<Column>();
  const take = (c: Column) => {
    if (c === "nothing" || taken.has(c)) return "nothing";
    taken.add(c);
    if (c === "size" || c === "sizeInMB") {
      taken.add("size");
      taken.add("sizeInMB");
    }
    return c;
  };
  if (t.head) return t.head.map((h) => take(named(h)));
  return Array.from({ length: width }, (_, i) => {
    const cells = t.rows.map((r) => r[i] ?? "").filter(Boolean);
    if (cells.length === 0) return "nothing";
    if (cells.every((c) => c.includes("@")))
      return take(taken.has("address") ? "oldUser" : "address");
    if (i === 0) return take("address");
    if (cells.every((c) => sizeLike.test(c))) {
      return take(cells.some((c) => Number.parseFloat(c) >= 100) ? "sizeInMB" : "size");
    }
    if (cells.every((c) => hostLike.test(c))) return take("host");
    return take(taken.has("password") ? "oldPassword" : "password");
  });
}

/** A line of a list, for the API. */
export interface Line {
  address: string;
  sizeBytes: bigint;
  password: string;
  fetchHost: string;
  fetchUsername: string;
  fetchPassword: string;
  fetchHourly: boolean;
}

const units: Record<string, number> = { k: 2 ** 10, m: 2 ** 20, g: 2 ** 30, t: 2 ** 40 };

/** A size as people write it. No size, or none that ends, is 0: the usual one. */
export function listedSize(text: string, unit: "m" | "g"): bigint | undefined {
  const t = text.trim().toLowerCase();
  if (!t || /^(unlimited|∞|0|none|-)$/.test(t)) return 0n;
  const m = /^(\d+(?:[.,]\d+)?)\s*([kmgt])?i?b?$/.exec(t);
  if (!m) return undefined;
  const n = Number((m[1] as string).replace(",", ".")) * (units[m[2] ?? unit] as number);
  return BigInt(Math.round(n));
}

export interface ListOptions {
  /** The domain of addresses without one. */
  domain: string;
  /** Where the mail of all is fetched from; a line can have a server of its own. */
  host: string;
  hourly: boolean;
}

/** The lines, with what is wrong with some of them, by their number from 0 on. */
export function linesOf(
  t: Table,
  columns: readonly Column[],
  o: ListOptions,
): { lines: Line[]; problems: Map<number, string> } {
  const problems = new Map<number, string>();
  const lines = t.rows.map((r, i) => {
    const of = (c: Column) => r[columns.indexOf(c)] ?? "";
    const typed = of("address").trim();
    const inMB = columns.includes("sizeInMB");
    const size = listedSize(inMB ? of("sizeInMB") : of("size"), inMB ? "m" : "g");
    if (!typed) problems.set(i, "It has no address.");
    else if (size === undefined) problems.set(i, "Its size is not a number.");
    const host = of("host").trim() || o.host.trim();
    // Without a password of its own there, it is the one that the mailbox gets here.
    const old = columns.includes("oldPassword") ? of("oldPassword") : of("password");
    if (host && !old && !problems.has(i)) {
      problems.set(i, `It has no password for ${host}.`);
    }
    return {
      address: typed && !typed.includes("@") ? `${typed}@${o.domain}` : typed,
      sizeBytes: size ?? 0n,
      password: of("password"),
      fetchHost: host,
      fetchUsername: host ? of("oldUser").trim() : "",
      fetchPassword: host ? old : "",
      fetchHourly: !!host && o.hourly,
    };
  });
  return { lines, problems };
}
