// SPDX-License-Identifier: AGPL-3.0-only

import {
  type Mailbox,
  type MailDomain,
  type MailRecord,
  MailRecordPurpose,
  MailRecordState,
  MailState,
  MailUse,
} from "@innkeeper/api";
import type { Tone } from "@innkeeper/ui";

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
export function mailRefreshInterval(domains: Pick<MailDomain, "state">[]): number {
  return domains.some((d) => d.state !== MailState.READY) ? 3_000 : 30_000;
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
    about: "Big providers want one. This one asks them for nothing yet.",
  },
  [MailRecordPurpose.IMAP]: { label: "Mail programs: mailboxes", about: "They find the server." },
  [MailRecordPurpose.SENDING]: { label: "Mail programs: sending", about: "They find the server." },
  [MailRecordPurpose.POP3]: { label: "Mail programs: POP3", about: "They find the server." },
  [MailRecordPurpose.SETTINGS]: {
    label: "Page with the settings",
    about: "For Thunderbird, iPhones and Macs, and for people.",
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

export function nameOf(address: string): string {
  return address.slice(0, address.lastIndexOf("@"));
}

/** Fuller ones first: those are the ones that will refuse mail. */
export function byFullness(boxes: Mailbox[]): Mailbox[] {
  const part = (b: Mailbox) => Number(b.usedBytes) / Number(b.sizeBytes || 1n);
  return [...boxes].sort((a, b) =>
    part(a) >= 0.9 || part(b) >= 0.9 ? part(b) - part(a) : a.address.localeCompare(b.address),
  );
}
