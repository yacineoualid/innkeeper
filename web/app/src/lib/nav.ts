// SPDX-License-Identifier: AGPL-3.0-only

import type { GetCurrentUserResponse, GetInstallationResponse } from "@innkeeper/api";
import {
  AppWindow,
  ArrowLeftRight,
  BookOpen,
  Boxes,
  ChartColumn,
  CircleArrowUp,
  CircleQuestionMark,
  Folder,
  FolderOpen,
  Globe,
  History,
  House,
  Landmark,
  ListChecks,
  type LucideIcon,
  Mail,
  MessagesSquare,
  Package,
  Palette,
  Plug,
  ReceiptText,
  Server,
  Settings,
  ShieldCheck,
  ShoppingCart,
  Sparkles,
  Store,
  Tag,
  Users,
} from "lucide-react";
import type { ProjectSection } from "./projects.ts";
import { can, customersWith, Permission, type PermissionName } from "./session.ts";
import { Feature } from "./setup.ts";
import { resellersOf, type Side } from "./side.tsx";

/** A page that the menu leads to. */
export interface NavPage {
  label: string;
  /** Its address. Those below it are the same page, unless another one is closer to them. */
  to: string;
  /** Other addresses that belong to it. */
  also?: string[];
  /** Those below its address are other pages. */
  exact?: boolean;
}

/** An entry of the menu: a page, or several that belong together and stand above it as tabs. */
export interface NavEntry extends NavPage {
  icon: LucideIcon;
  /** More than one, or none. */
  tabs?: NavPage[];
  /** How many things wait there for somebody: of what is on their list, and of nothing else. */
  waits?: number;
  /** It has a place in the bar at the bottom of a phone, if there is room. */
  bar?: boolean;
}

export interface NavGroup {
  /** What the entries have in common; none for the first ones. */
  label?: string;
  entries: NavEntry[];
}

type Maybe<T> = T | false;
const some = <T>(list: Maybe<T>[]) => list.filter((x): x is T => x !== false);

/** A group without those entries that are not for this person, or none if nothing is left. */
const group = (label: string | undefined, ...entries: Maybe<NavEntry>[]): NavGroup[] => {
  const left = some(entries);
  return left.length > 0 ? [{ label, entries: left }] : [];
};

/**
 * An entry for several pages, of which somebody sees some. With one of them left, the entry is that
 * page, by its own name.
 */
function several(
  label: string,
  icon: LucideIcon,
  tabs: Maybe<NavPage & { alone?: string }>[],
  more: Pick<NavEntry, "waits" | "bar"> = {},
): Maybe<NavEntry> {
  const [first, ...rest] = some(tabs);
  if (!first) return false;
  if (rest.length === 0)
    return { label: first.alone ?? first.label, icon, to: first.to, also: first.also, ...more };
  const pages = [first, ...rest].map(({ alone: _, ...page }) => page);
  return { label, icon, to: first.to, tabs: pages, ...more };
}

/** What is sold and paid for: the host's, or a reseller's own. */
const money = (sales: boolean, plans: boolean, domains: boolean) =>
  group(
    "Money",
    several("Orders and shop", ShoppingCart, [
      sales && { label: "Orders", to: "/console/sales/orders" },
      sales && { label: "Shop", to: "/console/sales/shop" },
    ]),
    several(
      "Bills",
      ReceiptText,
      [
        sales && { label: "Bills", to: "/console/sales/bills", also: ["/console/bills"] },
        sales && { label: "Payments", to: "/console/sales/payments" },
        sales && { label: "Not paid", to: "/console/sales/not-paid" },
        sales && { label: "Renewals", to: "/console/sales/renewals" },
      ],
      { bar: true },
    ),
    several(sales && plans ? "Products and plans" : "Products", Tag, [
      sales && { label: "Products", to: "/console/sales", also: ["/console/sales/products"] },
      plans && { label: "Plans", to: "/console/plans" },
      sales && domains && { label: "Domains", to: "/console/sales/domains" },
      sales && { label: "Vouchers", to: "/console/sales/vouchers" },
    ]),
    several("Numbers", ChartColumn, [
      sales && { label: "Numbers", to: "/console/sales/numbers" },
      sales && { label: "Books", to: "/console/sales/books" },
    ]),
    several("Seller and taxes", Landmark, [
      sales && { label: "Seller", to: "/console/sales/seller" },
      sales && { label: "Ways to pay", to: "/console/sales/ways-to-pay" },
      sales && { label: "Taxes", to: "/console/sales/taxes" },
      sales && { label: "Terms", to: "/console/sales/terms" },
    ]),
  );

/**
 * The menu of the staff, by their permissions and the features of the installation's profile. They
 * have it in the panel too, where they look after projects.
 */
export function consoleNav(
  me: GetCurrentUserResponse | undefined,
  installation: GetInstallationResponse | undefined,
  {
    ai = false,
    domains = true,
  }: {
    /** Whether there is a language model to ask. Without one, there is no word of it. */
    ai?: boolean;
    /** Whether the firm that is chosen sells domains, if several sell here. */
    domains?: boolean;
  } = {},
): NavGroup[] {
  const has = (feature: string) => installation?.features.includes(feature) ?? false;
  const may = (permission: PermissionName) => can(me, permission);
  const settingUp = installation !== undefined && !installation.setupFinished;
  const customers = has(Feature.Customers);
  const sales = has(Feature.Commerce) && may(Permission.SalesRead);
  const support = has(Feature.Support);
  return [
    ...group(
      undefined,
      { label: "Overview", icon: House, to: "/console", also: ["/console/needs"], bar: true },
      ai && { label: "Ask", icon: Sparkles, to: "/console/ask" },
      settingUp &&
        may(Permission.SettingsManage) && {
          label: "Finish setup",
          icon: ListChecks,
          to: "/console/setup",
        },
    ),
    ...group(
      customers ? "Customers" : "Hosting",
      several("Customers", Users, [
        customers &&
          may(Permission.CustomersRead) && { label: "Customers", to: "/console/customers" },
        has(Feature.Resellers) &&
          may(Permission.CustomersRead) && { label: "Resellers", to: "/console/resellers" },
      ]),
      several("Projects", FolderOpen, [
        may(Permission.HostingRead) && {
          label: "Projects",
          to: "/panel",
          also: ["/panel/projects"],
        },
        may(Permission.HostingRead) && { label: "Hosting accounts", to: "/console/accounts" },
        may(Permission.HostingRead) && { label: "WordPress", to: "/console/wordpress" },
      ]),
      may(Permission.HostingRead) && { label: "Domains", icon: Globe, to: "/console/domains" },
      several("Moves", ArrowLeftRight, [
        may(Permission.NodesManage) && {
          label: "Accounts",
          alone: "Moves",
          to: "/console/moves",
        },
        sales && { label: "From WHMCS", to: "/console/sales/whmcs" },
      ]),
    ),
    ...money(sales, customers && may(Permission.PlansRead), domains),
    ...group(
      "Support",
      several(
        "Tickets",
        MessagesSquare,
        [
          support && may(Permission.SupportRead) && { label: "Tickets", to: "/console/support" },
          support &&
            may(Permission.SupportRead) && {
              label: "Numbers",
              to: "/console/support/numbers",
            },
          customers &&
            may(Permission.ProjectsManage) && { label: "Abuse reports", to: "/console/reports" },
        ],
        { bar: true },
      ),
      support &&
        may(Permission.AnswersManage) && {
          label: "Help pages and news",
          icon: BookOpen,
          to: "/console/answers",
          tabs: [
            { label: "Help pages", to: "/console/answers" },
            { label: "News", to: "/console/answers/news" },
            { label: "Status page", to: "/console/answers/status" },
          ],
        },
    ),
    ...group(
      "Servers",
      may(Permission.NodesRead) && {
        label: "Servers",
        icon: Server,
        to: "/console/servers",
        bar: true,
      },
      several("Security", ShieldCheck, [
        may(Permission.NodesRead) && { label: "Advice", to: "/console/advice" },
        may(Permission.NodesRead) && { label: "Guard", to: "/console/guard" },
      ]),
      may(Permission.NodesRead) && {
        label: "Updates",
        icon: CircleArrowUp,
        to: "/console/updates",
      },
    ),
    ...group(
      undefined,
      several("Settings", Settings, [
        may(Permission.SettingsRead) && {
          label: "Settings",
          alone: "Settings",
          to: "/console/settings",
        },
        may(Permission.StaffRead) && { label: "Staff", to: "/console/staff" },
        customers && may(Permission.BrandsManage) && { label: "Brands", to: "/console/brands" },
        may(Permission.StaffManage) && { label: "Programs", to: "/console/programs" },
        may(Permission.AuditRead) && { label: "What happened", to: "/console/audit" },
        may(Permission.JobsRead) && { label: "Jobs", to: "/console/jobs" },
      ]),
    ),
  ];
}

/** The menu of a reseller's people for their customers: what is theirs, and nothing of the host's. */
export function resellerNav(
  side: Pick<Side, "can">,
  /** Whether customers can ask here. */
  support = false,
  /** Whether they sell here, or could begin to. */
  sales: boolean | "begin" = false,
): NavGroup[] {
  return [
    ...group(undefined, {
      label: "Overview",
      icon: House,
      to: "/console",
      also: ["/console/needs"],
      bar: true,
    }),
    ...group(
      "Customers",
      side.can(Permission.CustomersRead) && {
        label: "Customers",
        icon: Users,
        to: "/console/customers",
        bar: true,
      },
      several("Projects", FolderOpen, [
        side.can(Permission.ProjectsRead) && {
          label: "Projects",
          to: "/console/accounts",
          // What waits in a project of a customer is found there.
          also: ["/panel/projects"],
        },
        side.can(Permission.ProjectsRead) && { label: "WordPress", to: "/console/wordpress" },
      ]),
      side.can(Permission.ProjectsRead) && {
        label: "Domains",
        icon: Globe,
        to: "/console/domains",
      },
    ),
    ...(sales === "begin"
      ? group(
          "Money",
          { label: "Sell here", icon: ShoppingCart, to: "/console/sales" },
          side.can(Permission.PlansRead) && { label: "Plans", icon: Tag, to: "/console/plans" },
        )
      : money(sales, side.can(Permission.PlansRead), false)),
    ...group(
      "Support",
      support &&
        side.can(Permission.SupportRead) && {
          label: "Tickets",
          icon: MessagesSquare,
          to: "/console/support",
          bar: true,
        },
    ),
    ...group(
      "Your firm",
      side.can(Permission.BrandsManage) && {
        label: "Name and look",
        icon: Palette,
        to: "/console/brands",
      },
      side.can(Permission.ProgramsManage) && {
        label: "Programs",
        icon: Plug,
        to: "/console/programs",
      },
      { label: "What is your own", icon: Store, to: "/panel" },
    ),
  ];
}

/** The menu of a project: its sections, by the names under which its people look for them. */
function projectEntries(projectId: string): Maybe<NavEntry>[] {
  const at = (s: ProjectSection) =>
    `/panel/projects/${projectId}${s === "overview" ? "" : `/${s}`}`;
  const page = (s: ProjectSection, label: string, icon: LucideIcon, bar = false): NavEntry => ({
    label,
    icon,
    to: at(s),
    bar,
  });
  return [
    {
      ...page("overview", "Home", House, true),
      exact: true,
      also: [at("bring"), at("use"), at("lately"), "/panel/needs"],
    },
    { ...page("sites", "Sites", AppWindow, true), also: [at("new-site")] },
    page("email", "Email", Mail, true),
    page("domains", "Domains", Globe),
    // Its page has a tab for each.
    { ...page("apps", "Apps and databases", Boxes), also: [at("databases")] },
    page("files", "Files", Folder),
    page("backups", "Backups", History),
    page("security", "Security", ShieldCheck),
  ];
}

/**
 * The menu of a customer: the project that they look at, and what belongs to all of them. The first
 * page of a project is their home.
 */
export function panelNav(
  me: GetCurrentUserResponse,
  installation: GetInstallationResponse | undefined,
  {
    project,
    reads = false,
    domains = false,
    help,
  }: {
    /** The project that they look at, by its ID. */
    project?: string;
    /** Whether nobody knows yet which projects they have. */
    reads?: boolean;
    /** Whether they have a domain here. */
    domains?: boolean;
    /** Whether they can ask for help here or have done so. */
    help?: { offered: boolean; tickets: number };
  } = {},
): NavGroup[] {
  const has = (feature: string) => installation?.features.includes(feature) ?? false;
  const pays = has(Feature.Commerce) && customersWith(me, Permission.BillingRead).length > 0;
  const resellers = resellersOf(me);
  return [
    ...(project
      ? group(undefined, ...projectEntries(project))
      : group(
          undefined,
          !reads && {
            label: "Projects",
            icon: FolderOpen,
            to: "/panel",
            also: ["/panel/needs"],
            bar: true,
          },
        )),
    ...group(
      "Your account",
      pays && {
        label: "What you have",
        icon: Package,
        to: "/panel/products",
        also: ["/panel/order"],
      },
      // In a project, they are among its domains (ADR-0082).
      pays &&
        domains &&
        !project && { label: "Registered domains", icon: Globe, to: "/panel/domains" },
      pays && { label: "Bills", icon: ReceiptText, to: "/panel/bills", bar: !project },
      customersWith(me, Permission.PeopleRead).length > 0 && {
        label: "People",
        icon: Users,
        to: "/panel/people",
      },
      customersWith(me, Permission.ProgramsManage).length > 0 && {
        label: "Programs",
        icon: Plug,
        to: "/panel/programs",
      },
      !me.look &&
        !!help &&
        (help.offered || help.tickets > 0) && {
          label: "Help",
          icon: CircleQuestionMark,
          to: "/panel/help",
          bar: true,
        },
      resellers.length > 0 && {
        label: resellers.some((r) => r.reseller) ? "Your customers" : "What you sold",
        icon: Store,
        to: "/console",
      },
    ),
  ];
}

const below = (path: string, to: string) => path === to || path.startsWith(`${to}/`);

/**
 * Which entry an address belongs to: the one whose own address is the longest that it begins with. The
 * first pages of the two areas and of a project are only themselves. And on which of its tabs one is,
 * if on any: a single thing, such as one ticket, is on none.
 */
export function openEntry(groups: NavGroup[], path: string): { entry?: NavEntry; tab?: NavPage } {
  const here = path.length > 1 ? path.replace(/\/+$/, "") : path;
  let best: { entry: NavEntry; page: NavPage; long: number } | undefined;
  for (const { entries } of groups) {
    for (const entry of entries) {
      for (const page of entry.tabs ?? [entry]) {
        for (const to of [page.to, ...(page.also ?? [])]) {
          const alone = (page.exact && to === page.to) || to === "/console" || to === "/panel";
          if (alone ? here !== to : !below(here, to)) continue;
          if (!best || to.length > best.long) best = { entry, page, long: to.length };
        }
      }
    }
  }
  if (!best) return {};
  const { entry, page } = best;
  return { entry, tab: entry.tabs && page.to === here ? page : undefined };
}

/** The entries for the bar of a phone: four, and those that asked for it first. */
export function barEntries(groups: NavGroup[]): NavEntry[] {
  const all = groups.flatMap((g) => g.entries);
  const wanted = all.filter((e) => e.bar).slice(0, 4);
  const more = all.filter((e) => !wanted.includes(e)).slice(0, 4 - wanted.length);
  return all.filter((e) => wanted.includes(e) || more.includes(e));
}
