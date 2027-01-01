// SPDX-License-Identifier: AGPL-3.0-only

import { AiProvider, BackupTarget, Profile, type SetupAnswers } from "@innkeeper/api";
import { fitOf, wordsOf } from "./find.tsx";
import { Permission, type PermissionName } from "./session.ts";
import { Feature } from "./setup.ts";

/** The kinds of settings, in their order, by the end of their address. */
export const settingGroups = {
  installation: "This installation",
  email: "Email",
  backups: "Backups",
  ai: "AI",
} as const;

export type SettingGroup = keyof typeof settingGroups;

/** What can be set, by what it does, and other words that people use for it. */
export const settingNames = {
  purpose: ["What it is for", "profile purpose personal commercial customers sell shared features"],
  panel: ["The panel", "domain address url sslip https passkeys install.sh"],
  address: ["This server's addresses", "hostname ip ipv4 ipv6 public nat identity name"],
  nameServers: ["Name servers", "dns nameserver ns1 ns2 glue external registrar"],
  copies: ["Name servers elsewhere", "dns secondary slave axfr notify tsig key copy"],
  newSites: ["New sites", "addresses domain subdomain sslip wildcard temporary preview"],
  bring: ["Customers bring their own sites", "cpanel import archive upload move migrate cpmove"],
  contact: ["Contact for certificates", "email acme let's encrypt ssl tls https expire"],
  relay: ["What this server sends", "email mail smtp relay sender from password test notify alert"],
  projectMail: [
    "The mail of your projects",
    "email smtp relay port 25 spf reverse dns ptr blocklist",
  ],
  watchdog: [
    "If this server is off",
    "email alert watchdog healthchecks down uptime heartbeat monitor",
  ],
  place: ["Where they go", "backup s3 bucket directory disk storage target place secret key"],
  keep: ["How long they stay", "backup retention days weeks months keep delete old"],
  own: ["Innkeeper itself", "backup database keys settings disaster now"],
  kit: ["The key to all of it", "backup recovery kit restore rebuild lost server encryption"],
  provider: [
    "Whose model is asked",
    "ai anthropic claude openai chatgpt gpt google gemini mistral ollama key",
  ],
  model: [
    "The model, and what it may cost",
    "ai price budget tokens spend anonymous ip addresses privacy",
  ],
  uses: ["What it does for your customers", "ai draft tickets names domain shop first look"],
} as const satisfies Record<string, readonly [string, string]>;

export type SettingId = keyof typeof settingNames;

/** Whether a setting is what somebody looks for. more is what is said of it now, such as the name of a bucket. */
export function isSought(typed: string, id: SettingId, more = ""): boolean {
  const words = wordsOf(typed);
  const [name, other] = settingNames[id];
  return words.length === 0 || fitOf(words, name, `${other} ${more}`) !== undefined;
}

/** What is set on another page, and where that is. */
interface Elsewhere {
  name: string;
  where: string;
  words: string;
  to: string;
  may: PermissionName;
  with?: string;
}

const elsewhere: Elsewhere[] = [
  {
    name: "Who sells, and from which address you write",
    where: "Under Seller and taxes, at Seller",
    words: "email mail company legal name business firm invoice sender phone logo",
    to: "/console/sales/seller",
    may: Permission.SalesRead,
    with: Feature.Commerce,
  },
  {
    name: "Taxes",
    where: "Under Seller and taxes",
    words: "vat oss gst business rate",
    to: "/console/sales/taxes",
    may: Permission.SalesRead,
    with: Feature.Commerce,
  },
  {
    name: "Ways to pay",
    where: "Under Seller and taxes",
    words: "stripe card sepa bank account iban transfer gateway",
    to: "/console/sales/ways-to-pay",
    may: Permission.SalesRead,
    with: Feature.Commerce,
  },
  {
    name: "When somebody does not pay",
    where: "Under Bills, at Not paid",
    words: "email letters reminder dunning fee suspend late overdue days",
    to: "/console/sales/not-paid",
    may: Permission.SalesRead,
    with: Feature.Commerce,
  },
  {
    name: "Your name, logo and colours",
    where: "Under Brands",
    words: "brand look theme css white label address panel domain",
    to: "/console/brands",
    may: Permission.BrandsManage,
  },
  {
    name: "Ports, and who gets in",
    where: "On the page of each server, at Who gets in",
    words: "email mail firewall open close 25 22 ssh network private",
    to: "/console/servers",
    may: Permission.NodesRead,
  },
  {
    name: "Mail, FTP, disk limits and the scanner of a server",
    where: "On its page, at What it does",
    words: "email spam filter rspamd ftp quota virus clamav roles jobs of this server certificates",
    to: "/console/servers",
    may: Permission.NodesRead,
  },
  {
    name: "Who may work here",
    where: "Under Staff",
    words: "user admin role permission team invite email",
    to: "/console/staff",
    may: Permission.StaffRead,
  },
  {
    name: "Who is never shut out",
    where: "Under Security, at Guard",
    words: "ban fail2ban block allow whitelist ip brute force",
    to: "/console/guard",
    may: Permission.NodesRead,
  },
  {
    name: "Looking for updates",
    where: "Under Updates",
    words: "version upgrade new release github automatic",
    to: "/console/updates",
    may: Permission.NodesRead,
  },
  {
    name: "Keys for programs, and webhooks",
    where: "Under Programs",
    words: "api key token integration",
    to: "/console/programs",
    may: Permission.StaffManage,
  },
  {
    name: "How tickets are answered",
    where: "Under Tickets, at Settings",
    words: "email mail support desk mailbox imap departments hours answers sla close",
    to: "/console/support/settings",
    may: Permission.SettingsManage,
    with: Feature.Support,
  },
  {
    name: "What a project may have",
    where: "Under Products and plans, at Plans",
    words: "limits quota memory disk space package",
    to: "/console/plans",
    may: Permission.PlansManage,
    with: Feature.Customers,
  },
  {
    name: "How you sign in",
    where: "On your own page",
    words: "passkey password key two factor 2fa security language theme dark",
    to: "/console/account",
    may: Permission.SettingsRead,
  },
];

/** What fits of that, for somebody who may do it. */
export function setElsewhere(
  typed: string,
  can: (p: PermissionName) => boolean,
  features: string[],
): Elsewhere[] {
  const words = wordsOf(typed);
  if (words.length === 0) return [];
  return elsewhere.filter(
    (e) =>
      can(e.may) &&
      (!e.with || features.includes(e.with)) &&
      fitOf(words, e.name, `${e.words} ${e.where}`) !== undefined,
  );
}

/** Names one after the other, as in "ns1 and ns2". */
export const listed = (all: readonly string[]) =>
  all.length < 2 ? (all[0] ?? "") : `${all.slice(0, -1).join(", ")} and ${all.at(-1)}`;

/** What the installation is for, as a sentence. */
export function isFor(profile: Profile): string {
  switch (profile) {
    case Profile.PERSONAL_SERVER:
      return "Your own sites and apps, on this server";
    case Profile.PERSONAL_SHARED:
      return "Your sites and those of others, without bills";
    case Profile.COMMERCIAL_SINGLE:
      return "You sell hosting, on one server";
    case Profile.COMMERCIAL_SHARED:
      return "You sell hosting, on as many servers as you like";
    default:
      return "Not said yet";
  }
}

const givesPages: [feature: string, what: string][] = [
  [Feature.Customers, "customers who sign in here"],
  [Feature.Commerce, "a shop with bills"],
  [Feature.Support, "tickets"],
  [Feature.Resellers, "resellers"],
  [Feature.MultiServer, "more servers"],
];

/** Which pages that gives, and which not. */
export function pagesOfProfile(features: readonly string[]): string {
  const has = givesPages.filter(([f]) => features.includes(f)).map(([, what]) => what);
  const not = givesPages.filter(([f]) => !features.includes(f)).map(([, what]) => what);
  if (has.length === 0) return `There are no pages for ${listed(not).replace(" and ", " or ")}.`;
  return `There are pages for ${listed(has)}${not.length > 0 ? `, and none for ${listed(not).replace(" and ", " or ")}` : ""}.`;
}

/** Where backups go, as a sentence. */
export function placeSays(a: SetupAnswers | undefined): string {
  const b = a?.backups;
  switch (b?.target) {
    case BackupTarget.LOCAL:
      return `Into ${b.localPath}, on this server`;
    case BackupTarget.S3:
      return `To the bucket ${b.s3?.bucket}${b.s3?.endpoint ? `, at ${hostOf(b.s3.endpoint)}` : ""}`;
    // An earlier version let people choose this.
    case BackupTarget.REMOTE:
      return "Nowhere: another server over SSH is not offered any more";
    default:
      return "Nowhere: nothing is backed up";
  }
}

/** The host in an address, or what was typed if it is none. */
export function hostOf(url: string): string {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

/** Whether there is a provider to ask. */
export const hasAi = (p: AiProvider | undefined) =>
  p !== undefined && p !== AiProvider.NONE && p !== AiProvider.UNSPECIFIED;
