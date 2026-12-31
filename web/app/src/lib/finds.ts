// SPDX-License-Identifier: AGPL-3.0-only

import { type Timestamp, timestampDate } from "@bufbuild/protobuf/wkt";
import { type Found, FoundKind, FoundState } from "@innkeeper/api";
import {
  AppWindow,
  Boxes,
  Database,
  FolderOpen,
  Globe,
  type LucideIcon,
  Mail,
  MessagesSquare,
  ReceiptText,
  Server,
  Shield,
  User,
  Users,
} from "lucide-react";
import type { Asked } from "./asked.ts";
import type { Entry, Into } from "./find.tsx";
import { moneyText } from "./money.ts";
import { inHowLong, sinceWhen } from "./needs.ts";
import { formatBytes } from "./nodes.ts";

/** The picture of each kind of thing. */
export const foundIcons: Record<FoundKind, LucideIcon> = {
  [FoundKind.UNSPECIFIED]: Globe,
  [FoundKind.CUSTOMER]: Users,
  [FoundKind.PERSON]: User,
  [FoundKind.SITE]: AppWindow,
  [FoundKind.PROJECT]: FolderOpen,
  [FoundKind.DOMAIN]: Globe,
  [FoundKind.MAILBOX]: Mail,
  [FoundKind.MAIL_ADDRESS]: Mail,
  [FoundKind.DATABASE]: Database,
  [FoundKind.APP]: Boxes,
  [FoundKind.TICKET]: MessagesSquare,
  [FoundKind.BILL]: ReceiptText,
  [FoundKind.SERVER]: Server,
  [FoundKind.ADDRESS]: Shield,
};

const states: Partial<Record<FoundState, string>> = {
  [FoundState.UP]: "up",
  [FoundState.DOWN]: "does not work",
  [FoundState.LOCKED]: "closed to visitors",
  [FoundState.SUSPENDED]: "switched off",
  [FoundState.LEADS_HERE]: "leads here",
  [FoundState.LEADS_ELSEWHERE]: "does not lead here yet",
  [FoundState.PAID]: "paid",
  [FoundState.NOT_PAID]: "not paid yet",
  [FoundState.OVERDUE]: "late",
  [FoundState.CREDIT_NOTE]: "a credit note",
  [FoundState.ANSWERED]: "answered",
  [FoundState.CLOSED]: "closed",
};

/** What somebody should see at once. */
const bad = new Set([FoundState.DOWN, FoundState.OVERDUE, FoundState.WAITS, FoundState.SHUT_OUT]);

const small = (text: string | undefined) =>
  text ? text.charAt(0).toLowerCase() + text.slice(1) : undefined;
const day = (at: Timestamp | undefined) =>
  at && timestampDate(at).toLocaleDateString(undefined, { day: "numeric", month: "long" });
const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

/** How it is with it, or whose it is: the words behind the name. */
function hintOf(f: Found, host: boolean, now: Date): string {
  const of = f.customer ? ` of ${f.customer}` : "";
  const state = states[f.state];
  const words = (...all: (string | undefined | false)[]) => all.filter(Boolean).join(", ");
  switch (f.kind) {
    case FoundKind.CUSTOMER:
      return words("customer", count(f.count, "site", "sites"), f.plan);
    case FoundKind.PERSON:
      return words(`person${of}`, f.detail);
    case FoundKind.SITE:
      return host || of ? words(`site${of}`, state) : words(f.detail || "site", state);
    case FoundKind.PROJECT:
      return words(`project${of}`, state ?? f.plan);
    case FoundKind.DOMAIN:
      return words(`domain${of}`, state);
    case FoundKind.MAILBOX:
      return words(
        `mailbox${of}`,
        !host && `${formatBytes(f.usedBytes)} of ${formatBytes(f.sizeBytes)}`,
      );
    case FoundKind.MAIL_ADDRESS:
      return words(`address${of}`, "sent on to others");
    case FoundKind.DATABASE:
      return `database${of}`;
    case FoundKind.APP:
      return `app${of}`;
    case FoundKind.TICKET:
      return words(
        `ticket${of}`,
        f.state === FoundState.WAITS ? `waits ${small(sinceWhen(f.at, now))}` : state,
      );
    case FoundKind.BILL:
      return words(host || of ? f.customer : day(f.at), f.amount && moneyText(f.amount), state);
    case FoundKind.SERVER: {
      const full = small(inHowLong(f.fullAt, now));
      return words(
        "server",
        f.state === FoundState.DOWN && "does not answer",
        full && `its disk is full ${/^\d/.test(full) ? `on ${full}` : full}`,
      );
    }
    default:
      return "";
  }
}

const project = (id: string, section = "") => `/panel/projects/${id}${section}`;

/** Where it leads. host says that somebody looks after others here, and not after their own. */
function wayTo(f: Found, host: boolean): { to: string; asked?: Asked } {
  switch (f.kind) {
    case FoundKind.CUSTOMER:
      return { to: `/console/customers/${f.id}` };
    case FoundKind.PERSON:
      return { to: `/console/customers/${f.customerId}`, asked: { show: "People" } };
    case FoundKind.SITE:
      return { to: project(f.projectId, `/sites/${f.name}`) };
    case FoundKind.DOMAIN:
      if (f.id) {
        return {
          to: project(f.projectId, "/domains"),
          asked: { open: "domain", which: f.name },
        };
      }
      if (f.domainId) {
        return {
          to: host ? "/console/sales/domains" : `/panel/domains/${f.customerId}/${f.domainId}`,
        };
      }
      return { to: project(f.projectId, "/email"), asked: { open: "mail", which: f.name } };
    case FoundKind.MAILBOX:
      return {
        to: project(f.projectId, "/email"),
        asked: { open: "mail", which: f.name, show: f.name },
      };
    case FoundKind.MAIL_ADDRESS:
      return { to: project(f.projectId, "/email"), asked: { open: "mail", which: f.name } };
    case FoundKind.DATABASE:
      return { to: project(f.projectId, "/databases") };
    case FoundKind.APP:
      return { to: project(f.projectId, "/apps") };
    case FoundKind.TICKET:
      return { to: host ? `/console/support/${f.id}` : `/panel/help/${f.id}` };
    case FoundKind.BILL:
      return { to: `/${host ? "console" : "panel"}/bills/${f.customerId}/${f.id}` };
    case FoundKind.SERVER:
      return { to: `/console/servers/${f.id}` };
    default:
      return { to: project(f.projectId) };
  }
}

const inside: Partial<Record<FoundKind, Into["kind"]>> = {
  [FoundKind.CUSTOMER]: "customer",
  [FoundKind.SITE]: "site",
  [FoundKind.MAILBOX]: "mailbox",
};

/** What the server found, as the finder has it. */
export function foundEntries(
  found: Found[],
  { host, guards = false, now = new Date() }: { host: boolean; guards?: boolean; now?: Date },
): Entry[] {
  return found.flatMap((f): Entry[] => {
    if (f.kind === FoundKind.ADDRESS) return addressEntries(f, guards, now);
    const label =
      f.kind === FoundKind.TICKET
        ? `“${f.name}”`
        : f.kind === FoundKind.BILL
          ? `Bill ${f.name}`
          : f.name;
    const kind = inside[f.kind];
    return [
      {
        id: `found ${f.kind} ${f.id || f.domainId || f.name} ${f.customerId}`,
        kind: "Go to",
        label,
        icon: foundIcons[f.kind],
        hint: hintOf(f, host, now),
        tone: bad.has(f.state) || f.fullAt ? "danger" : undefined,
        fit: f.fit,
        into: kind && { kind, id: f.id, name: f.name, projectId: f.projectId },
        ...wayTo(f, host),
      },
    ];
  });
}

/** An address on the internet: whether Guard keeps it out, and what can be done about it. */
function addressEntries(f: Found, guards: boolean, now: Date): Entry[] {
  const out = f.state === FoundState.SHUT_OUT;
  const guess = f.count > 0 ? `, after ${count(f.count, "wrong password", "wrong passwords")}` : "";
  const one = { icon: Shield, to: "/console/guard", fit: 0 };
  return [
    {
      ...one,
      id: "address",
      kind: "Go to",
      label: f.name,
      hint: out
        ? `shut out by Guard ${small(sinceWhen(f.at, now)) ?? ""}${guess}`
        : "not shut out by Guard",
      tone: out ? "danger" : undefined,
      asked: { show: "Banned addresses" },
    },
    ...(guards && out
      ? [
          {
            ...one,
            id: "address-in",
            kind: "Do" as const,
            label: `Let ${f.name} in again`,
            hint: "there you confirm it",
            asked: { show: "Banned addresses" },
          },
        ]
      : []),
    ...(guards
      ? [
          {
            ...one,
            id: "address-never",
            kind: "Do" as const,
            label: `Never shut out ${f.name}`,
            hint: "for your own office",
            asked: { open: "never" as const, fill: f.name, show: "Never ban an address" },
          },
        ]
      : []),
  ];
}
