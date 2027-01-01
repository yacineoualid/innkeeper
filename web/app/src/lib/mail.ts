// SPDX-License-Identifier: AGPL-3.0-only

import { timestampDate } from "@bufbuild/protobuf/wkt";
import {
  type Mailbox,
  type MailDomain,
  type MailFetch,
  MailFetchState,
  MailListState,
  type MailPassword,
  type MailRecord,
  MailRecordPurpose,
  MailRecordState,
  type MailSource,
  MailState,
  MailUse,
  type Message,
  MessageState,
  SpamLevel,
  type StoppedSender,
  StopReason,
} from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";
import { formatDay, formatTime, inWords } from "./format.ts";
import { formatBytes } from "./nodes.ts";

/** How mail programs connect (ADR-0037, decision 3). */
export const mailPorts = { imap: 993, sending: 465, pop3: 995 } as const;

export function describeMailUse(use: MailUse): { label: string; tone: Tone } {
  switch (use) {
    case MailUse.USED:
      return { label: "Mail comes here", tone: "success" };
    case MailUse.NOT_YET:
      return { label: "Not used yet", tone: "neutral" };
    case MailUse.NO_LONGER:
      return { label: "Mail goes elsewhere", tone: "warning" };
    default:
      return { label: "Looking…", tone: "neutral" };
  }
}

export function describeMailState(state: MailState): { label: string; tone: Tone } {
  switch (state) {
    case MailState.READY:
      return { label: "Ready", tone: "success" };
    case MailState.FAILED:
      return { label: "Failed", tone: "danger" };
    default:
      return { label: "Applying", tone: "info" };
  }
}

/** Often while something is under way, and now and then for what others change. */
export function mailRefreshInterval(
  domains: Pick<MailDomain, "state">[],
  boxes: Pick<Mailbox, "fetch">[] = [],
): number {
  return domains.some((d) => d.state !== MailState.READY) || boxes.some((b) => fetchGoesOn(b.fetch))
    ? 3_000
    : 30_000;
}

/** Whether mail comes from another server, or waits for that. */
export function fetchGoesOn(f: Pick<MailFetch, "state"> | undefined): boolean {
  return f?.state === MailFetchState.WAITING || f?.state === MailFetchState.FETCHING;
}

const messagesCame = (n: bigint) =>
  n === 1n ? "1 message came" : `${n.toLocaleString("en")} messages came`;

/** What goes on with mail of another server, in a sentence or two. */
export function describeFetch(f: MailFetch): { text: string; tone: Tone } {
  switch (f.state) {
    case MailFetchState.WAITING:
      return { text: `Mail from ${f.host} is fetched as soon as it is its turn.`, tone: "info" };
    case MailFetchState.FETCHING:
      if (f.placing) {
        return {
          text: `The mail from ${f.host} is here, and goes into the mailbox.`,
          tone: "info",
        };
      }
      return {
        text: f.bytes
          ? `Fetching mail from ${f.host}: ${formatBytes(f.bytes)} so far.`
          : `Fetching mail from ${f.host}.`,
        tone: "info",
      };
    case MailFetchState.FAILED:
      return { text: f.problem, tone: "danger" };
  }
  // Done, or over.
  const parts = f.fetchedAt
    ? [`${messagesCame(f.brought)} from ${f.host}, the last time at ${formatTime(f.fetchedAt)}.`]
    : [`Nothing came from ${f.host}.`];
  if (f.state === MailFetchState.ENDED) parts.push("Nothing is fetched any more.");
  else if (f.nextAt) parts.push(`Again at ${formatTime(f.nextAt)}.`);
  return { text: parts.join(" "), tone: "success" };
}

/** What to know of some providers before one tries to fetch from them. */
export function fetchAdvice(
  host: string,
): { tone: "info" | "warning"; text: string; link?: { text: string; href: string } } | undefined {
  const name = host.trim().toLowerCase().replace(/\.$/, "");
  const of = (...ends: string[]) => ends.some((e) => name === e || name.endsWith(`.${e}`));
  if (of("gmail.com", "googlemail.com", "google.com")) {
    return {
      tone: "info",
      text: "Google wants two-step verification, and a password for apps, which you make in your Google account. The usual password does not work. Messages with several labels come once for each.",
      link: {
        text: "How to make one",
        href: "https://support.google.com/accounts/answer/185833",
      },
    };
  }
  if (of("office365.com", "outlook.com", "office.com", "hotmail.com")) {
    return {
      tone: "warning",
      text: "Microsoft takes no passwords over IMAP any more, so nothing can be fetched from there this way. Copy the folders with a mail program that has both mailboxes, such as Thunderbird or Outlook.",
    };
  }
  return undefined;
}

/** What each record is for, in a few words. */
export const recordPurposes: Record<MailRecordPurpose, { label: string; about: string }> = {
  [MailRecordPurpose.UNSPECIFIED]: { label: "Other", about: "" },
  [MailRecordPurpose.MX]: { label: "Where mail goes (MX)", about: "Others bring your mail here." },
  [MailRecordPurpose.SPF]: {
    label: "Who may send (SPF)",
    about: "Without it, others take your mail for spam.",
  },
  [MailRecordPurpose.DKIM]: {
    label: "Your signature (DKIM)",
    about: "Others see by it that a message is from you, and unchanged.",
  },
  [MailRecordPurpose.DMARC]: {
    label: "What to do with fakes (DMARC)",
    about: "Big providers want one. It has them send reports, too.",
  },
  [MailRecordPurpose.IMAP]: { label: "Mail programs: mailboxes", about: "They find the server." },
  [MailRecordPurpose.SENDING]: { label: "Mail programs: sending", about: "They find the server." },
  [MailRecordPurpose.POP3]: { label: "Mail programs: POP3", about: "They find the server." },
  [MailRecordPurpose.SETTINGS]: {
    label: "Page with the settings",
    about: "For Thunderbird, iPhones and Macs, and for people.",
  },
  [MailRecordPurpose.WEBMAIL]: {
    label: "Webmail",
    about: "People read their mail in the browser there.",
  },
  [MailRecordPurpose.TLS_REPORTS]: {
    label: "Reports about encryption",
    about: "Others say whether they could bring your mail here safely.",
  },
};

const needed = new Set([
  MailRecordPurpose.MX,
  MailRecordPurpose.SPF,
  MailRecordPurpose.DKIM,
  MailRecordPurpose.DMARC,
]);

/** Whether mail does not work well without a record. The others are a convenience. */
export function isNeeded(r: Pick<MailRecord, "purpose">): boolean {
  return needed.has(r.purpose);
}

export function describeRecordState(state: MailRecordState): { label: string; tone: Tone } {
  switch (state) {
    case MailRecordState.THERE:
      return { label: "Found", tone: "success" };
    case MailRecordState.MISSING:
      return { label: "Missing", tone: "warning" };
    case MailRecordState.OTHER:
      return { label: "Another one", tone: "warning" };
    default:
      return { label: "No answer", tone: "neutral" };
  }
}

const gib = 1n << 30n;

/** A size as in a form's field, in GiB. */
export function sizeText(bytes: bigint): string {
  return String(Math.round((Number(bytes) / Number(gib)) * 100) / 100);
}

/** What a form's field says, in bytes, or what is wrong with it. */
export function sizeFrom(text: string): { bytes: bigint } | { error: string } {
  const n = Number(text.trim().replace(",", "."));
  if (!text.trim() || !Number.isFinite(n) || n < 0.01 || n > 1024) {
    return { error: "Enter a size from 0.01 to 1,024 GiB." };
  }
  return { bytes: BigInt(Math.round(n * Number(gib))) };
}

/** Addresses from a field with one on each line, or between commas. */
export function addressesFrom(text: string): string[] {
  return text
    .split(/[\s,;]+/)
    .map((a) => a.trim())
    .filter(Boolean);
}

/** One line about a domain, such as "2 mailboxes, 1 address that leads to others". */
export function describeContents(boxes: number, addresses: number): string {
  const parts = [boxes === 1 ? "1 mailbox" : `${boxes || "No"} mailboxes`];
  if (addresses) {
    parts.push(
      addresses === 1
        ? "1 address that leads to others"
        : `${addresses} addresses that lead to others`,
    );
  }
  return parts.join(", ");
}

/** When a password was last used, or nothing if the server has not said. */
export function passwordUse(p: MailPassword): string {
  if (p.lastUsedOn) return `last used on ${formatDay(p.lastUsedOn)}`;
  if (!p.unusedSince) return "";
  // Somebody made it since the server looks, or it is older than that.
  const made = p.createdAt && timestampDate(p.createdAt).toISOString().slice(0, 10);
  return made === p.unusedSince ? "not used yet" : `not used since ${formatDay(p.unusedSince)}`;
}

export function nameOf(address: string): string {
  return address.slice(0, address.lastIndexOf("@"));
}

const domainPart = (address: string) => address.slice(address.lastIndexOf("@") + 1);

/** Some addresses in a line, without the domain where it is that of the one they belong to: "hello and tom". */
export function shortly(addresses: string[], of: string): string {
  const names = addresses.map((a) => (domainPart(a) === domainPart(of) ? nameOf(a) : a));
  return names.length < 2
    ? (names[0] ?? "")
    : `${names.slice(0, -1).join(", ")} and ${names.at(-1)}`;
}

/** Who can read a mailbox, by its passwords: each is for one phone or one program. */
export function whoReads(passwords: number): string {
  if (passwords === 0) return "Nobody can sign in to it: it has no password.";
  return passwords === 1
    ? "One phone or program reads it."
    : `${inWords(passwords)} phones and programs read it.`;
}

/** What reads it, by what somebody has called the password: "Anna's phone" is one. */
export function whatReads(name: string): "phone" | "computer" | "other" {
  const low = name.toLowerCase();
  if (/phone|handy|android|pixel|galaxy|mobile|tablet|ipad/.test(low)) return "phone";
  return /laptop|computer|macbook|\bmac\b|\bpc\b|desktop|notebook|outlook|thunderbird/.test(low)
    ? "computer"
    : "other";
}

/** What there is in a sentence, such as "Three mailboxes, and two addresses that lead to others." */
export function mailInWords(boxes: number, leads: number): string {
  const first =
    boxes === 1 ? "One mailbox" : boxes > 0 ? `${inWords(boxes)} mailboxes` : "No mailbox";
  if (leads === 0) return `${first}.`;
  return `${first}, and ${
    leads === 1
      ? "one address that leads to others"
      : `${inWords(leads).toLowerCase()} addresses that lead to others`
  }.`;
}

/** Fuller ones first: those are the ones that will refuse mail. */
export function byFullness(boxes: Mailbox[]): Mailbox[] {
  const part = (b: Mailbox) => Number(b.usedBytes) / Number(b.sizeBytes || 1n);
  return [...boxes].sort((a, b) =>
    part(a) >= 0.9 || part(b) >= 0.9 ? part(b) - part(a) : a.address.localeCompare(b.address),
  );
}

/** How strict a mailbox can be with spam. */
export const spamLevels: {
  level: SpamLevel;
  label: string;
  /** The same where there is little room. */
  brief?: string;
  about: string;
}[] = [
  {
    level: SpamLevel.STRICT,
    label: "Strict",
    about: "The least doubt is enough for Junk. Look there now and then for what is not spam.",
  },
  {
    level: SpamLevel.NORMAL,
    label: "Normal",
    about: "What looks like spam goes into Junk, and what clearly is spam is refused.",
  },
  {
    level: SpamLevel.CAREFUL,
    label: "Careful",
    about: "Only what is most likely spam goes into Junk, and what clearly is spam is refused.",
  },
  {
    level: SpamLevel.OFF,
    label: "Let everything in",
    brief: "Everything",
    about: "All of it goes to the inbox, spam too.",
  },
];

/** What a server's spam filter learned from the people who have mailboxes there. */
export function describeLearned(spam: bigint, good: bigint, enough: number): string {
  const messages = `${spam.toLocaleString("en")} spam and ${good.toLocaleString("en")} good messages`;
  if (spam === 0n && good === 0n) {
    return `It learned nothing yet. It learns when people move messages into Junk or out of it, and uses that from ${enough} of each on.`;
  }
  return spam >= enough && good >= enough
    ? `It learned from ${messages} that people moved into Junk or out of it.`
    : `It learned from ${messages} that people moved into Junk or out of it, and uses that from ${enough} of each on.`;
}

/** Why a sender was stopped, and what helps. */
export function describeStop(
  s: Pick<
    StoppedSender,
    "reason" | "refused" | "recipients" | "spam" | "messages" | "networks" | "mailboxId"
  >,
): { what: string; help: string } {
  const n = (of: number) => of.toLocaleString("en");
  switch (s.reason) {
    case StopReason.NOBODY_THERE:
      return {
        what: `Within an hour, ${n(s.refused)} of the ${n(s.recipients)} addresses that it wrote to did not exist.`,
        help: "An old list of addresses does that, and so does a site that somebody broke into. Find out what wrote to them, and stop that first.",
      };
    case StopReason.SPAM:
      return {
        what: `Within an hour, ${n(s.spam)} of its ${n(s.messages)} messages looked like spam.`,
        help: s.mailboxId
          ? "Most likely somebody else knows a password of the mailbox."
          : "Look for a form that robots fill in, or a site that somebody broke into, and stop that first.",
      };
    case StopReason.NETWORKS:
      return {
        what: `Within an hour, it was used from ${n(s.networks)} networks.`,
        help: "Nobody travels that fast: others know a password of the mailbox.",
      };
    default:
      return { what: "It behaved like a spammer.", help: "Ask your host for more." };
  }
}

/** How many of a server's messages could prove that they are from the domain. */
export function describeProof(s: Pick<MailSource, "messages" | "passed">): {
  label: string;
  tone: Tone;
} {
  if (s.passed >= s.messages) return { label: "All proved", tone: "success" };
  if (s.passed === 0n) return { label: "None proved", tone: "warning" };
  const n = (v: bigint) => v.toLocaleString("en");
  return { label: `${n(s.passed)} of ${n(s.messages)} proved`, tone: "warning" };
}

/** What a list of senders of spam says about an address. */
export function describeListing(state: MailListState): { label: string; tone: Tone } {
  switch (state) {
    case MailListState.CLEAN:
      return { label: "Not on it", tone: "success" };
    case MailListState.LISTED:
      return { label: "On the list", tone: "danger" };
    case MailListState.NO_SENDER:
      return { label: "On it as a place without mail", tone: "warning" };
    default:
      return { label: "It does not answer", tone: "neutral" };
  }
}

/** What became of a message, in a word and with the server's own. */
export function describeMessage(m: Pick<Message, "state" | "out" | "said" | "score" | "signs">): {
  label: string;
  tone: Tone;
  more: string;
} {
  const spam =
    m.score !== undefined && m.score >= 4
      ? `It looked like spam (${m.score}: ${m.signs || "no signs"}).`
      : "";
  switch (m.state) {
    case MessageState.ARRIVED:
      return {
        label: m.out ? "Arrived" : "In the mailbox",
        tone: "success",
        more: m.out ? "The next server took it." : spam,
      };
    case MessageState.JUNK:
      return { label: "In Junk", tone: "warning", more: spam };
    case MessageState.WAITING:
      return {
        label: "Waits",
        tone: "info",
        more: m.said ? `It is tried again. The last time: ${m.said}` : "It is on its way.",
      };
    case MessageState.REFUSED:
      return { label: m.out ? "Came back" : "Refused", tone: "danger", more: m.said };
    case MessageState.NOT_PASSED_ON:
      return { label: "Not passed on", tone: "warning", more: spam || "It looked like spam." };
    default:
      return { label: "Unknown", tone: "neutral", more: m.said };
  }
}
