// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  type FindResponse,
  type ListMailResponse,
  MailService,
  type Site,
  SiteService,
  WordPressService,
} from "@innkeeper/api";
import {
  ArrowLeftRight,
  CircleArrowUp,
  Eye,
  FileText,
  FolderOpen,
  KeyRound,
  Mail,
  MessagesSquare,
  Pencil,
  ReceiptText,
  Smartphone,
  Tag,
  Users,
} from "lucide-react";
import { siteAt, siteDoings, sitePages } from "../../lib/doings.ts";
import type { Entry, Into } from "../../lib/find.tsx";
import { sinceWhen } from "../../lib/needs.ts";
import { formatBytes } from "../../lib/nodes.ts";
import { Permission, type PermissionName } from "../../lib/session.ts";
import { wordPressUpdates } from "../../lib/wordpress.ts";

const small = (text = "") => text.charAt(0).toLowerCase() + text.slice(1);

/** What there is to do with one site, and its pages. */
export function useSiteEntries(
  into: Into | undefined,
  { canManage, enter }: { canManage: (projectId: string) => boolean; enter: (site: Site) => void },
): Entry[] {
  const on = into?.kind === "site";
  const { data } = useQuery(
    SiteService.method.listSites,
    { projectId: into?.projectId ?? "" },
    { enabled: on, staleTime: 10_000 },
  );
  const site = on ? data?.sites.find((s) => s.id === into.id) : undefined;
  const manages = !!site && canManage(site.projectId);
  const updates = useQuery(
    WordPressService.method.readWordPress,
    { siteId: site?.id ?? "" },
    { enabled: manages && site.wordpress && !site.installation, staleTime: 300_000, retry: false },
  ).data?.wordpress;
  if (!site) return [];
  const newer = updates ? wordPressUpdates(updates) : [];
  const [write, ...rest] = siteDoings(site, {
    canManage: manages,
    own: true,
    into: () => enter(site),
  });
  return [
    ...(write ? [write] : []),
    ...(newer.length > 0
      ? [
          {
            id: "updates",
            kind: "Do",
            label: newer.length === 1 ? "Update one thing" : `Update ${newer.length} things`,
            icon: CircleArrowUp,
            hint: newer
              .slice(0, 3)
              .map((u) => u.label.replace(/ \(.*\)$/, ""))
              .join(", "),
            words: "plugins themes wordpress upgrade version",
            to: siteAt(site),
          } satisfies Entry,
        ]
      : []),
    ...rest,
    {
      id: "page",
      kind: "Go to",
      label: "Its page",
      icon: FileText,
      hint: site.domains.find((d) => d.primary)?.name,
      words: "overview page views numbers",
      to: siteAt(site),
    },
    {
      id: "files",
      kind: "Go to",
      label: "Its files",
      icon: FolderOpen,
      words: "folder ftp upload",
      to: `/panel/projects/${site.projectId}/files`,
    },
    ...sitePages(site, true),
  ];
}

/** What there is to do with one mailbox. */
export function useMailboxEntries(
  into: Into | undefined,
  {
    canManage,
    webmail,
  }: { canManage: (projectId: string) => boolean; webmail: (mailboxId: string) => void },
): Entry[] {
  const on = into?.kind === "mailbox";
  const { data } = useQuery(
    MailService.method.listMail,
    { projectId: into?.projectId ?? "" },
    { enabled: on, staleTime: 10_000 },
  );
  if (!on || !data) return [];
  return mailboxEntries(into, data, canManage(into.projectId), webmail);
}

function mailboxEntries(
  into: Into,
  mail: ListMailResponse,
  canManage: boolean,
  webmail: (mailboxId: string) => void,
): Entry[] {
  const box = mail.mailboxes.find((m) => m.id === into.id);
  const to = `/panel/projects/${into.projectId}/email`;
  const [name = "", domain = ""] = into.name.split("@");
  const one = { open: "mail", which: into.name } as const;
  return [
    {
      id: "phone",
      kind: "Do",
      label: "Set it up on a phone or a computer",
      icon: Smartphone,
      words: "iphone android outlook thunderbird imap smtp settings",
      to,
      asked: {
        ...one,
        which: domain,
        show: mail.mayOpen
          ? "Webmail, and settings for mail programs"
          : "Settings for mail programs",
      },
    },
    ...(canManage
      ? [
          {
            id: "password",
            kind: "Do",
            label: "Give it a new password",
            icon: KeyRound,
            hint: "one for each device",
            words: "lost forgotten change reset",
            to,
            asked: { ...one, part: "passwords", show: into.name },
          } satisfies Entry,
        ]
      : []),
    ...(canManage && mail.mayOpen
      ? [
          {
            id: "webmail",
            kind: "Do",
            label: "Open it in the browser",
            icon: Eye,
            hint: "a new tab",
            words: "webmail read roundcube login",
            run: () => webmail(into.id),
          } satisfies Entry,
        ]
      : []),
    ...(canManage
      ? [
          {
            id: "forward",
            kind: "Do",
            label: "Send its mail on to somebody",
            icon: ArrowLeftRight,
            words: "forward copy redirect",
            to,
            asked: { ...one, which: domain, part: "address", fill: name, show: "New address" },
          } satisfies Entry,
        ]
      : []),
    {
      id: "page",
      kind: "Go to",
      label: "Its page",
      icon: Mail,
      hint: box && `${formatBytes(box.usedBytes)} of ${formatBytes(box.sizeBytes)}`,
      words: "size spam fetch",
      to,
      asked: { ...one, show: into.name },
    },
  ];
}

/** What whoever looks after a customer does with them, and what the server has not found by a name. */
export function customerEntries(
  into: Into,
  inside: FindResponse["inside"],
  can: (permission: PermissionName) => boolean,
  { sells, support, tickets }: { sells: boolean; support: boolean; tickets: number },
): Entry[] {
  const to = `/console/customers/${into.id}`;
  const [project, ...others] = inside?.projects ?? [];
  const one = project && others.length === 0 ? project : undefined;
  const plans = [...new Set(inside?.projects.map((p) => p.plan).filter(Boolean))];
  const n = (count: number, name: string, many = `${name}s`) =>
    `${count} ${count === 1 ? name : many}`;
  const list: (Entry | false | undefined)[] = [
    {
      id: "look",
      kind: "Do",
      label: `Look as ${into.name} sees it`,
      icon: Eye,
      hint: "asks why, and they read it",
      words: "login customer view impersonate panel",
      to,
      asked: { show: "Look as this customer" },
    },
    support &&
      can(Permission.SupportAnswer) && {
        id: "write",
        kind: "Do",
        label: "Write to them",
        icon: Pencil,
        hint: "a ticket",
        words: "email message contact",
        to: `/console/support?to=${into.id}`,
      },
    sells &&
      can(Permission.SalesManage) && {
        id: "bill",
        kind: "Do",
        label: "Write a bill",
        icon: ReceiptText,
        words: "invoice new",
        to,
        asked: { open: "bill", show: "New bill" },
      },
    can(Permission.ProjectsManage) && {
      id: "plan",
      kind: "Do",
      label: "Change the plan",
      icon: Tag,
      hint: plans.length === 1 ? plans[0] : undefined,
      words: "upgrade larger smaller limits space",
      to: one ? `/panel/projects/${one.id}/use` : to,
      asked: one ? undefined : { show: "Projects" },
    },
    !!inside?.mailboxes && {
      id: "mailboxes",
      kind: "Go to",
      label: n(inside.mailboxes, "mailbox", "mailboxes"),
      icon: Mail,
      hint: formatBytes(inside.mailBytes),
      words: "email",
      to: one ? `/panel/projects/${one.id}/email` : to,
      asked: one ? undefined : { show: "Projects" },
    },
    // Those that there is room for stand there themselves.
    !!inside?.waiting &&
      inside.waiting > tickets && {
        id: "tickets",
        kind: "Go to",
        label: `${n(inside.waiting, "ticket")} ${inside.waiting === 1 ? "waits" : "wait"}`,
        icon: MessagesSquare,
        hint: small(sinceWhen(inside.waitingSince)),
        tone: "danger",
        words: "support question",
        to: "/console/support",
      },
    !!inside?.bills && {
      id: "bills",
      kind: "Go to",
      label: n(inside.bills, "bill"),
      icon: ReceiptText,
      hint: inside.unpaid > 0 ? `${inside.unpaid} not paid` : "all paid",
      words: "invoice payment",
      to,
      asked: { show: "Bills and payments" },
    },
    {
      id: "page",
      kind: "Go to",
      label: "Their page",
      icon: Users,
      words: "customer people projects",
      to,
    },
  ];
  return list.filter((e) => !!e);
}
