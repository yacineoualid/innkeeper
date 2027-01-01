// SPDX-License-Identifier: AGPL-3.0-only

import {
  type GetMoveResponse,
  type Move,
  type MoveDatabaseReport,
  type MoveLine,
  type MoveMailboxReport,
  type MoveNameReport,
  MoveNews,
  MovePart,
  type MoveReport,
  MoveState,
  MoveWord,
} from "@innkeeper/api";
import type { BadgeTone, TimelineStep } from "@innkeeper/ui";
import { formatTime } from "./format.ts";
import { formatBytes } from "./nodes.ts";

const states: Record<MoveState, { label: string; tone: BadgeTone }> = {
  [MoveState.UNSPECIFIED]: { label: "Unknown", tone: "neutral" },
  [MoveState.LOOKING]: { label: "Being read", tone: "info" },
  [MoveState.LOOKED]: { label: "Not begun", tone: "neutral" },
  [MoveState.UNUSABLE]: { label: "Cannot be taken", tone: "danger" },
  [MoveState.MOVING]: { label: "Coming here", tone: "info" },
  [MoveState.FAILED]: { label: "Broke off", tone: "danger" },
  [MoveState.MOVED]: { label: "Here, not live", tone: "warning" },
  [MoveState.LIVE]: { label: "Live", tone: "success" },
  [MoveState.GIVEN_UP]: { label: "Given up", tone: "neutral" },
  [MoveState.WAITING]: { label: "In the queue", tone: "neutral" },
};

export function describeMove(
  m: Pick<Move, "state"> & Partial<Pick<Move, "again" | "oldServerId">>,
): { label: string; tone: BadgeTone } {
  if (m.again) {
    return m.state === MoveState.WAITING
      ? { label: "Waits for changes", tone: "neutral" }
      : { label: "Gets changes", tone: "info" };
  }
  if (m.oldServerId && m.state === MoveState.LOOKED) {
    return { label: "Waits for you", tone: "lamp" };
  }
  return states[m.state] ?? states[MoveState.UNSPECIFIED];
}

/** Whether the server is at it. */
export const goesOn = (m: Pick<Move, "state"> | undefined) =>
  m?.state === MoveState.LOOKING || m?.state === MoveState.MOVING || m?.state === MoveState.WAITING;

const parts: Record<MovePart, string> = {
  [MovePart.UNSPECIFIED]: "Other",
  [MovePart.ACCOUNT]: "The account",
  [MovePart.FILES]: "Files",
  [MovePart.SITES]: "Sites and domains",
  [MovePart.DATABASES]: "Databases",
  [MovePart.USERS]: "Users of databases",
  [MovePart.JOBS]: "Scheduled jobs",
  [MovePart.KEYS]: "SSH keys",
  [MovePart.CERTIFICATES]: "Certificates",
  [MovePart.DNS]: "DNS",
  [MovePart.MAIL]: "Mail",
  [MovePart.FTP]: "FTP",
  [MovePart.OTHER]: "Other",
};

const words: Record<MoveWord, { label: string; tone: BadgeTone }> = {
  [MoveWord.UNSPECIFIED]: { label: "Unknown", tone: "neutral" },
  [MoveWord.COMES]: { label: "Comes along", tone: "success" },
  [MoveWord.CHANGES]: { label: "Changes", tone: "info" },
  [MoveWord.STAYS]: { label: "Stays behind", tone: "warning" },
  [MoveWord.DECIDE]: { label: "Decide", tone: "danger" },
};

const news: Record<MoveNews, { label: string; tone: BadgeTone }> = {
  [MoveNews.UNSPECIFIED]: { label: "Unknown", tone: "neutral" },
  [MoveNews.NEW]: { label: "New", tone: "success" },
  [MoveNews.CHANGED]: { label: "Changed", tone: "info" },
  [MoveNews.GONE]: { label: "Gone there", tone: "warning" },
  [MoveNews.REFUSED]: { label: "Not here", tone: "danger" },
};

export const describeNews = (n: MoveNews) => news[n] ?? news[MoveNews.UNSPECIFIED];

export const partName = (part: MovePart) => parts[part] ?? parts[MovePart.OTHER];

export const describeWord = (word: MoveWord) => words[word] ?? words[MoveWord.UNSPECIFIED];

/** The lines of a list by what they are about, in the list's own order. */
export function byPart(lines: readonly MoveLine[]): { part: string; lines: MoveLine[] }[] {
  const out: { part: string; lines: MoveLine[] }[] = [];
  for (const line of lines) {
    const part = partName(line.part);
    const last = out.at(-1);
    if (last?.part === part) last.lines.push(line);
    else out.push({ part, lines: [line] });
  }
  return out;
}

/** What the server is at, in words. */
export function atWords(
  m: Pick<Move, "state" | "at" | "bytesRead" | "bytes" | "oldServerHost">,
): string {
  if (m.oldServerHost) return fromServerWords(m);
  const read =
    m.bytesRead > 0n
      ? m.bytes > 0n
        ? ` ${formatBytes(m.bytesRead)} of ${formatBytes(m.bytes)} of the archive are read.`
        : ` ${formatBytes(m.bytesRead)} are read.`
      : "";
  if (m.state === MoveState.LOOKING) return `The server reads the archive.${read}`;
  switch (m.at) {
    case "":
    case "starting":
      return "The server begins.";
    case "waiting":
      return "It waits for the server, which makes the project first.";
    case "places":
      return "The server makes the places for the files.";
    case "files":
      return `The server unpacks the files.${read}`;
    case "mail":
      return `The server fills the mailboxes.${read}`;
    case "certificates":
      return "The server takes over the certificates.";
    default:
      return `The server loads the database ${m.at}.${read}`;
  }
}

/** What goes on with an account of a running server (ADR-0063). */
function fromServerWords(
  m: Pick<Move, "state" | "at" | "bytesRead" | "bytes" | "oldServerHost">,
): string {
  const came = m.bytesRead > 0n ? ` ${formatBytes(m.bytesRead)} came so far.` : "";
  if (m.state === MoveState.WAITING) {
    return "It waits for its turn. The page of the old server says what is before it.";
  }
  if (m.state === MoveState.LOOKING) {
    if (m.at === "packing") {
      return `cPanel packs it on ${m.oldServerHost}, without its files and its mail.`;
    }
    if (m.at === "fetching") return `What was packed is being fetched.${came}`;
    return "What was packed is being read.";
  }
  switch (m.at) {
    case "":
    case "starting":
      return "The server begins.";
    case "waiting":
      return "It waits for the server, which makes the project first.";
    case "files":
      return `Its files are being fetched from ${m.oldServerHost}.${came}${
        m.bytes > 0n
          ? ` It has ${formatBytes(m.bytes)} there: what is here already does not come again.`
          : ""
      }`;
    case "places":
      return "The files are being looked through.";
    case "mail":
      return `Its mail is being fetched from ${m.oldServerHost}.`;
    case "certificates":
      return "The server takes over the certificates.";
    default:
      return `The server loads the database ${m.at}.`;
  }
}

const count = (n: bigint | number, one: string, many: string) =>
  `${Number(n).toLocaleString("en-GB")} ${Number(n) === 1 ? one : many}`;

/** What came along, in a sentence. */
export const cameAlong = (r: MoveReport) =>
  `${count(r.files, "file", "files")} in ${count(r.folders, "folder", "folders")} came along, ${formatBytes(r.bytes)} in all.`;

/** What somebody should know of a database, or nothing if all of it is here. */
export function databaseTrouble(d: MoveDatabaseReport): string {
  return [
    d.problem,
    d.cut ? "The end of its dump is missing in the archive." : "",
    d.expectedTables > d.tables
      ? `It has ${count(d.tables, "table", "tables")} here, and ${d.expectedTables} in the archive.`
      : "",
    d.failed > 0
      ? `${count(d.failed, "statement", "statements")} failed${d.errors.length > 0 ? `: ${d.errors.join("; ")}` : ""}.`
      : "",
  ]
    .filter(Boolean)
    .join(" ");
}

/** What came into a mailbox, and what did not. */
export const mailboxWords = (m: MoveMailboxReport) =>
  [
    m.messages > 0n || !m.problem
      ? `${count(m.messages, "message", "messages")}, ${formatBytes(m.bytes)}.`
      : "",
    m.problem,
  ]
    .filter(Boolean)
    .join(" ");

/** The report as a text to keep, with the list that it came from. */
/** What is said of a name that no file with settings had beside a password. */
const BY_HAND =
  "No settings were found that have it with a password. Change it where a site uses it.";

/** The files with settings that have a new name of a database now. */
export function nameFiles(n: Pick<MoveNameReport, "count" | "files">): string {
  const more = Number(n.count) - n.files.length;
  return `${n.files.join(", ")}${more > 0 ? ` and ${count(more, "more file", "more files")}` : ""}`;
}

export function reportText(
  r: Pick<GetMoveResponse, "move" | "lines" | "report" | "changes">,
): string {
  const m = r.move;
  const out = [
    `The account ${m?.accountName} (${m?.domain}), from ${m?.oldServerHost || m?.archive}`,
    `Project here: ${m?.projectName}. ${describeMove(m ?? { state: MoveState.UNSPECIFIED }).label}.`,
  ];
  if (m?.problem) out.push(m.problem);
  if (r.report) {
    out.push("", "WHAT CAME OF IT", cameAlong(r.report));
    if (r.report.rewritten > 0) {
      out.push(
        `${count(r.report.rewritten, ".htaccess file has", ".htaccess files have")} the home's new path.`,
      );
    }
    for (const d of r.report.databases) {
      out.push(
        `Database ${d.name}: ${databaseTrouble(d) || `${count(d.tables, "table", "tables")}, all of it.`}`,
      );
    }
    for (const u of r.report.users) {
      out.push(
        u.found
          ? `Database user ${u.name}: it has its old password.`
          : `Database user ${u.name}: it has a new password. ${u.files.length > 0 ? `These files name it: ${u.files.join(", ")}` : "No file names it."}`,
      );
    }
    for (const n of r.report.names) {
      out.push(
        `${n.from} is ${n.to} here. ${n.count > 0n ? `The settings have that: ${nameFiles(n)}` : BY_HAND}`,
      );
    }
    for (const b of r.report.mailboxes) out.push(`Mailbox ${b.address}: ${mailboxWords(b)}`);
    for (const c of r.report.certificates) out.push(`Certificate of ${c.domain}: ${c.problem}`);
    for (const l of r.report.leftOut) {
      out.push(
        `Left out, ${count(l.count, "file", "files")}: ${l.reason} ${l.examples.join(", ")}`,
      );
    }
  }
  if (r.changes.length > 0) {
    out.push("", "CHANGED ON THE OLD SERVER SINCE");
    for (const c of r.changes) {
      out.push(
        `${describeNews(c.news).label}: ${c.name} (${partName(c.part)})${c.text ? `. ${c.text}` : ""}`,
      );
    }
  }
  for (const g of byPart(r.lines)) {
    out.push("", g.part.toUpperCase());
    for (const l of g.lines) {
      out.push(`${describeWord(l.word).label}: ${l.name}${l.text ? `. ${l.text}` : ""}`);
    }
  }
  return `${out.join("\n")}\n`;
}

/**
 * The way of an account from another server to this one, in steps (ADR-0085). compared is what came of the look at both
 * servers. An archive has no server to compare it with, and none that leads its visitors here.
 */
export function itsWay(m: Move, compared: string): TimelineStep[] {
  const running = m.oldServerId !== "";
  const here = m.state === MoveState.MOVED || m.state === MoveState.LIVE || m.again;
  const live = m.state === MoveState.LIVE || !!m.switch?.here;
  const chosen = m.projectId !== "";
  const looked = m.state !== MoveState.LOOKING && m.state !== MoveState.WAITING;
  const over = m.state === MoveState.GIVEN_UP;
  const done: [id: string, done: boolean, title: string, text: string][] = [
    ["looked", looked || chosen, "Looked at", looked || chosen ? formatTime(m.createdAt) : "Soon"],
    ["chosen", chosen, "Chosen", chosen ? `Becomes ${m.projectName}` : "What becomes of it"],
    [
      "here",
      here,
      "Here",
      here ? formatTime(m.fetchedAt ?? m.endedAt ?? m.startedAt) : "Files, databases and mail",
    ],
    ...(running
      ? ([["compared", compared !== "", "Compared", compared || "With the old server"]] as [
          string,
          boolean,
          string,
          string,
        ][])
      : []),
    [
      "live",
      live,
      running ? "Switched over" : "Live",
      live ? formatTime(m.switch?.switchedAt ?? m.liveAt) : "Visitors come here",
    ],
  ];
  // Nobody has to compare. Once it is live, what was not done does not come next.
  const next = over || live ? -1 : done.findIndex(([, is]) => !is);
  return done.map(([id, is, title, text], i) => ({
    id,
    state: is ? "done" : i === next ? "next" : "later",
    title,
    children: text,
  }));
}
