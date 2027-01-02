// SPDX-License-Identifier: AGPL-3.0-only

import { createClient } from "@connectrpc/connect";
import { useQuery, useTransport } from "@connectrpc/connect-query";
import {
  FindService,
  FoundKind,
  HelpPageService,
  HostingService,
  MailService,
  OpenNeedKind,
  type Site,
  SiteService,
  WordPressService,
} from "@innkeeper/api";
import { Finder, type FinderItem, Notice } from "@innkeeper/ui";
import { useNavigate } from "@tanstack/react-router";
import { BookOpen, LifeBuoy, UserPlus } from "lucide-react";
import { type RefObject, useMemo, useState } from "react";
import { useDebounced } from "../../lib/debounce.ts";
import {
  allGuides,
  guideEntries,
  hostDoings,
  ownDoings,
  pagesOf,
  projectDoings,
  quietPages,
  siteDoings,
  sitePages,
} from "../../lib/doings.ts";
import { errorMessage } from "../../lib/errors.ts";
import { type Entry, fitOf, type Into, shown, sortFound, wordsOf } from "../../lib/find.tsx";
import { foundEntries } from "../../lib/finds.ts";
import type { NavGroup } from "../../lib/nav.ts";
import { linkOf, sinceWhen, useNeeds, useWhoseNeeds } from "../../lib/needs.ts";
import { keepOpened, openedLately } from "../../lib/opened.ts";
import { can, customersWith, isStaff, Permission, useCurrentUser } from "../../lib/session.ts";
import { Feature, useInstallation } from "../../lib/setup.ts";
import { useSide } from "../../lib/side.tsx";
import { useHelp } from "../../lib/support.ts";
import { openInNewTab } from "../../lib/tabs.ts";
import { useWide } from "../../lib/wide.ts";
import { type Adding, readMailbox } from "../../lib/windows.ts";
import { signInAddress } from "../../lib/wordpress.ts";
import { helpLanguage, pageHref } from "../support/Pages.tsx";
import { customerEntries, useMailboxEntries, useSiteEntries } from "./useInto.ts";

/** How long somebody has not typed when the server is asked. */
const pause = 150;

/** What the finder is told of what is typed. It stands outside, as somebody can type before the rest is there. */
export interface Typed {
  typed: string;
  setTyped: (typed: string) => void;
  /** For what somebody has pressed Enter before it was found. */
  early: RefObject<string>;
}

/**
 * "Find or do" (ADR-0080): the pages that somebody has, what they can do there, and with a few letters all that
 * is theirs. It opens a place, and does nothing itself.
 */
export function FindOrDo({
  menu,
  projectId,
  onAdd,
  open,
  setOpen,
  typed,
  setTyped,
  early,
}: {
  menu: NavGroup[];
  projectId?: string;
  onAdd: (add: Adding) => void;
  open: boolean;
  setOpen: (open: boolean) => void;
} & Typed) {
  const navigate = useNavigate();
  const wide = useWide();
  const transport = useTransport();
  const me = useCurrentUser().data;
  const side = useSide();
  const resellerId = useWhoseNeeds();
  const staff = isStaff(me);
  // Whoever looks after others: the staff everywhere, and a reseller's people on their side.
  const host = staff || resellerId !== "";
  const may = staff ? (p: Parameters<typeof side.can>[0]) => can(me, p) : side.can;
  const installation = useInstallation().data;
  const has = (feature: string) => installation?.features.includes(feature) ?? false;
  const sells = host && (staff ? has(Feature.Commerce) : side.firmId !== "");
  const [into, setInto] = useState<Into>();
  const [trouble, setTrouble] = useState<{ error?: string; href?: string; what?: string }>();
  const words = useMemo(() => wordsOf(typed), [typed]);

  // What the server finds. Nobody else hears of what is typed: it goes in the body of the request.
  const paused = useDebounced(typed.trim(), pause);
  const settled = typed.trim() === "" ? "" : paused;
  const asks = settled.replace(/\s/g, "").length > 1;
  const within = into?.kind === "customer" ? into.id : "";
  const looks = open && !!me && (into ? within !== "" : asks);
  const find = useQuery(
    FindService.method.find,
    { words: settled, resellerId, customerId: within },
    {
      enabled: looks,
      // What was found stays until something else is, but not from one customer to the next.
      placeholderData: (was) => (was && !!was.inside === (within !== "") ? was : undefined),
      staleTime: 10_000,
      gcTime: 60_000,
      retry: false,
    },
  );
  const current = typed.trim() === settled && !find.isPlaceholderData;
  const found = looks ? (find.data?.found ?? []) : [];

  // What is known here, of the project that is open.
  const projects = useQuery(
    HostingService.method.listAccounts,
    {},
    { enabled: open && (!!projectId || !!into), staleTime: 10_000 },
  );
  const accounts = projects.data?.accounts;
  const canManage = (id: string) =>
    accounts?.find((a) => a.id === id)?.permissions.includes(Permission.HostingManage) ?? false;
  const inProject = { enabled: open && !!projectId, staleTime: 10_000 };
  const theirSites = useQuery(SiteService.method.listSites, { projectId }, inProject);
  const sites = theirSites.data?.sites;
  const theirMail = useQuery(MailService.method.listMail, { projectId }, inProject);
  const mail = theirMail.data;
  // Until all of that is there, something that fits better may come.
  const busy =
    (looks && (find.isFetching || !current)) ||
    (typed.trim() !== "" && [projects, theirSites, theirMail].some((q) => q.isLoading));
  const help = useHelp();
  const pages = useQuery(
    HelpPageService.method.listHelpPages,
    { language: helpLanguage() },
    { enabled: open && !host, staleTime: 300_000, retry: false },
  ).data?.pages;
  const needs = useNeeds().data?.needs;

  /** Opens something for which the server has to be asked first, in a new tab. */
  async function enter(what: string, address: () => Promise<string>) {
    setTrouble(undefined);
    try {
      const href = await openInNewTab(address);
      if (href) setTrouble({ href, what });
      else close();
    } catch (e) {
      setTrouble({ error: errorMessage(e) });
    }
  }
  const intoWordPress = (site: Site) =>
    void enter(`WordPress of ${site.name}`, async () => {
      const client = createClient(WordPressService, transport);
      const { wordpress: wp } = await client.readWordPress({ siteId: site.id });
      const name = me?.user?.name;
      const who = wp?.administrators.find((a) => a.displayName === name) ?? wp?.administrators[0];
      if (!who) throw new Error("Nobody in this WordPress may do everything in it.");
      return signInAddress(await client.signInToWordPress({ siteId: site.id, login: who.login }));
    });
  const webmail = (mailboxId: string) =>
    void enter("the webmail", async () => {
      const res = await createClient(MailService, transport).openMailbox({ mailboxId });
      return `${res.url}#${res.ticket}`;
    });

  const siteThings = useSiteEntries(open ? into : undefined, { canManage, enter: intoWordPress });
  const mailboxThings = useMailboxEntries(open ? into : undefined, { canManage, webmail });
  const things = into
    ? into.kind === "customer"
      ? customerEntries(into, find.data?.inside, may, {
          sells,
          support: has(Feature.Support),
          tickets: found.filter((f) => f.kind === FoundKind.TICKET).length,
        })
      : [...siteThings, ...mailboxThings]
    : undefined;

  const manages = !!projectId && canManage(projectId);
  const domain = mail?.domains[0]?.name;
  const waits = needs?.find((n) => n.kind === OpenNeedKind.TICKET && !n.awayUntil);
  const known: Entry[] = things ?? [
    ...(projectId ? projectDoings(projectId, { canManage: manages, mail: domain }) : []),
    ...(sites ?? []).flatMap((s) =>
      siteDoings(s, { canManage: manages, into: () => intoWordPress(s) }),
    ),
    ...(host
      ? hostDoings({
          can: may,
          staff,
          customers: has(Feature.Customers) || !staff,
          sells,
          support: has(Feature.Support),
          waits: waits && { to: waits.link, hint: sinceWhen(waits.since)?.toLowerCase() },
        })
      : me?.look
        ? []
        : ownDoings({
            asks: !!help?.offered,
            pays: has(Feature.Commerce) && customersWith(me, Permission.BillingManage).length > 0,
            invites: customersWith(me, Permission.PeopleManage).length > 0,
          })),
    ...pagesOf(menu),
    ...(projectId ? quietPages(projectId) : []),
    ...(sites ?? []).flatMap((s) => sitePages(s)),
    ...(staff
      ? guideEntries
      : (pages ?? []).map(
          (p): Entry => ({
            id: `help ${p.slug}`,
            kind: "Read",
            label: p.title,
            icon: BookOpen,
            hint: "help page",
            words: p.begins,
            to: pageHref(p),
          }),
        )),
  ];

  const memory = me?.user && !me.look ? { user: me.user.id, side: resellerId } : undefined;
  const there = foundEntries(found, {
    host,
    guards: staff && can(me, Permission.NodesManage),
  }).map((e) => ({
    ...e,
    old: !current && fitOf(words, e.label, e.words) === undefined,
  }));
  const groups: [string, Entry[]][] = (() => {
    if (into && words.length === 0) {
      // What there is by its name comes before how many of the others there are.
      const all = [...there.map((e) => ({ ...e, into: undefined })), ...(things ?? [])];
      return (["Do", "Go to"] as const)
        .map((k): [string, Entry[]] => [k, all.filter((e) => e.kind === k)])
        .filter(([, list]) => list.length > 0);
    }
    if (words.length === 0) {
      const lately = memory ? openedLately(memory.user, memory.side) : [];
      const often = known.filter((e) => e.kind === "Do").slice(0, 4);
      return (
        [
          ["You opened lately", lately],
          ["Often done", oftenDone(known, sites ?? []) ?? often],
        ] as [string, Entry[]][]
      ).filter(([, list]) => list.length > 0);
    }
    const some = sortFound(words, known, there);
    const filled =
      busy || into
        ? []
        : fillIn(
            typed,
            known,
            there,
            mail?.domains.map((d) => d.name),
          );
    if (filled.length > 0) return [["Do", filled]];
    if (some.length > 0 || busy) return some;
    return [
      [
        "Nothing here has that name",
        nothing(typed.trim(), { host, staff, may, help: !!help?.offered, pages: !!pages?.length }),
      ],
    ];
  })();
  const entries = groups.flatMap(([, list]) => list);
  const n = entries.length;

  function close() {
    setOpen(false);
    setTyped("");
    setInto(undefined);
    setTrouble(undefined);
  }
  function choose(item: FinderItem) {
    const e = entries.find((x) => x.id === item.id);
    if (!e) return;
    if (e.run) return e.run();
    if (e.add) {
      close();
      return onAdd(e.add);
    }
    if (!e.to) return;
    if (/^https?:/.test(e.to)) window.open(e.to, "_blank", "noopener");
    else if (e.to.startsWith("/store/")) location.assign(e.to);
    else {
      const { to, search, hash } = linkOf(e.to);
      void navigate({ to, search, hash, state: e.asked ? { asked: e.asked } : undefined });
    }
    if (memory) keepOpened(memory.user, memory.side, e);
    close();
  }
  function goInto(item: FinderItem) {
    const next = entries.find((x) => x.id === item.id)?.into;
    if (!next) return;
    setInto(next);
    setTyped("");
    setTrouble(undefined);
  }

  return (
    <Finder
      open={open}
      onOpenChange={(to) => (to ? setOpen(true) : close())}
      title="What do you want to find or do?"
      placeholder={
        into
          ? into.kind === "customer"
            ? "What about them?"
            : "What about it?"
          : wide
            ? "Find something, or say what you want to do"
            : "Find something, or do it"
      }
      words={typed}
      onWords={setTyped}
      inside={into?.name}
      onLeave={() => setInto(undefined)}
      groups={shown(groups, words)}
      busy={busy}
      early={early}
      said={busy ? "" : n === 1 ? "1 result" : `${n} results`}
      onChoose={choose}
      onInto={goInto}
    >
      {trouble?.error ? (
        <Notice tone="danger">{trouble.error}</Notice>
      ) : trouble?.href ? (
        <Notice tone="info">
          Your browser blocked the new tab. Within a minute,{" "}
          <a
            href={trouble.href}
            target="_blank"
            rel="noopener noreferrer"
            className="font-medium text-primary-fg underline underline-offset-2"
            onClick={close}
          >
            open {trouble.what} here
          </a>
          .
        </Notice>
      ) : find.error && asks ? (
        <Notice tone="danger">{errorMessage(find.error)}</Notice>
      ) : undefined}
    </Finder>
  );
}

const often = [
  /^Edit .* in WordPress$/,
  /^Add a mailbox$/,
  /^Take .* back to an earlier day$/,
  /^Ask for help$/,
  /^Add a customer$/,
  /^Answer whoever waits longest$/,
  /^Write a bill$/,
];

/** What most people come for, for the first site if there are several. */
function oftenDone(known: Entry[], sites: Site[]): Entry[] | undefined {
  const first = sites.find((s) => s.wordpress) ?? sites[0];
  const list = often
    .map((label) => {
      const all = known.filter((e) => e.kind === "Do" && label.test(e.label));
      return all.find((e) => first && e.label.includes(first.name)) ?? all[0];
    })
    .filter((e) => e !== undefined)
    .slice(0, 4);
  return list.length > 0 ? list : undefined;
}

const named = /^[\p{L}\p{N}][\p{L}\p{N} .&'_-]*$/u;

/**
 * What is left over of what somebody typed goes into the form: "mailbox lea" opens it with lea in it. Only if
 * nothing here has such a name.
 */
export function fillIn(
  typed: string,
  known: Entry[],
  found: Entry[],
  domains: string[] = [],
): Entry[] {
  const all = typed.trim().split(/\s+/);
  const words = wordsOf(typed);
  if (all.length < 2 || known.some((e) => fitOf(words, e.label, e.words) !== undefined)) return [];
  const some = (label: string) => known.find((e) => e.kind === "Do" && e.label === label);
  // The words for the thing come first, and the name behind them.
  const after = (label: string, what: RegExp) => {
    const e = some(label);
    const rest = e && what.exec(typed.trim())?.[1];
    return e && rest && named.test(rest) ? { e, rest } : undefined;
  };
  const near = found.some((e) => (e.fit ?? 3) < 3);
  const lead = "(?:add |new |create |make )?(?:an? )?";
  const box = after(
    "Add a mailbox",
    new RegExp(`^${lead}(?:mailbox|mail|email|e-mail) (\\S+)$`, "i"),
  );
  const add = box?.e.add;
  if (box && add?.what === "mailbox" && !near) {
    const { name } = readMailbox(box.rest);
    return domains.slice(0, 3).map((domain) => ({
      ...box.e,
      id: `${box.e.id} ${domain}`,
      label: `Add the mailbox ${name}@${domain}`,
      hint: "with its name filled in",
      add: { ...add, domain, name },
    }));
  }
  const site = after("Add a site", new RegExp(`^${lead}(?:site|website) (\\S+)$`, "i"));
  if (site && !near)
    return [filled(site.e, `Add the site ${site.rest.toLowerCase()}`, site.rest.toLowerCase())];
  const customer = after("Add a customer", new RegExp(`^${lead}(?:customer|client) (.+)$`, "i"));
  if (customer && !near)
    return [filled(customer.e, `Add the customer “${customer.rest}”`, customer.rest)];
  return [];
}

const filled = (e: Entry, label: string, fill: string): Entry => ({
  ...e,
  label,
  hint: "the form, with the name in it",
  asked: { ...e.asked, fill },
});

/** What helps whoever finds nothing. */
function nothing(
  typed: string,
  {
    host,
    staff,
    may,
    help,
    pages,
  }: {
    host: boolean;
    staff: boolean;
    may: ReturnType<typeof useSide>["can"];
    help: boolean;
    pages: boolean;
  },
): Entry[] {
  return [
    ...(host && may(Permission.CustomersManage) && named.test(typed)
      ? [
          {
            id: "new-customer",
            kind: "Do",
            label: `Add the customer “${typed}”`,
            icon: UserPlus,
            hint: "the form, with the name in it",
            to: "/console/customers",
            asked: { open: "customer", fill: typed, show: "New customer" },
          } satisfies Entry,
        ]
      : []),
    ...(!host && help
      ? [
          {
            id: "ask",
            kind: "Do",
            label: `Ask us about “${typed}”`,
            icon: LifeBuoy,
            to: "/panel/help",
            asked: { open: "question", fill: typed, show: "Ask for help" },
          } satisfies Entry,
        ]
      : []),
    ...(staff
      ? [
          {
            id: "guides",
            kind: "Read",
            label: "Look through the guides",
            icon: BookOpen,
            to: allGuides,
          } satisfies Entry,
        ]
      : pages
        ? [
            {
              id: "help-pages",
              kind: "Read",
              label: "All help pages",
              icon: BookOpen,
              to: `/store/help?language=${helpLanguage()}`,
            } satisfies Entry,
          ]
        : []),
  ];
}
