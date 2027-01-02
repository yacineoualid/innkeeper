// SPDX-License-Identifier: AGPL-3.0-only

import type { Site } from "@innkeeper/api";
import {
  AppWindow,
  ArrowLeftRight,
  BookOpen,
  Boxes,
  Copy,
  CreditCard,
  Database,
  Download,
  Eye,
  FolderOpen,
  Gauge,
  Globe,
  History,
  KeyRound,
  type LucideIcon,
  Mail,
  Megaphone,
  MessageCircle,
  MessagesSquare,
  Package,
  Pencil,
  ReceiptText,
  Server,
  Settings,
  Shield,
  ShoppingBag,
  ShoppingCart,
  SquareTerminal,
  Tag,
  Upload,
  UserPlus,
  Users,
} from "lucide-react";
import type { Asked } from "./asked.ts";
import type { Entry } from "./find.tsx";
import { addressOf } from "./glance.ts";
import type { NavGroup } from "./nav.ts";
import { partsOf, type SitePart } from "./projects.ts";
import { Permission, type PermissionName } from "./session.ts";
import type { Adding } from "./windows.ts";

/** Something that people do here. It leads to where one does it, and that asks as always. */
interface Doing {
  label: string;
  icon: LucideIcon;
  to: string;
  hint?: string;
  words?: string;
  asked?: Asked;
  /** Or the small window that it opens, in place of leading there. */
  add?: Adding;
}

const doing = (d: Doing | false | undefined): Entry[] =>
  d
    ? [
        {
          id: `do ${d.to} ${d.label}`,
          kind: "Do",
          label: d.label,
          icon: d.icon,
          hint: d.hint,
          words: d.words,
          to: d.to,
          asked: d.asked,
          add: d.add,
        },
      ]
    : [];

/** Other words for the pages, by the end of their address. */
export const pageWords: Record<string, string> = {
  // The host's.
  "/console": "home start dashboard",
  "/console/ask": "ai assistant question chat",
  "/console/setup": "wizard install",
  "/console/customers": "clients users",
  "/console/resellers": "agencies",
  "/console/accounts": "whm cpanel accounts limits quota system user",
  "/console/domains": "dns zones records",
  "/console/wordpress": "updates plugins themes vulnerabilities holes security wp toolkit",
  "/console/moves": "migrate transfer cpanel import",
  "/console/sales/whmcs": "migrate import billing",
  "/console/sales/orders": "store checkout cart sold bought",
  "/console/sales/shop": "store checkout order form cart",
  "/console/sales/bills": "invoices",
  "/console/sales/payments": "bank transfer stripe transactions money received",
  "/console/sales/not-paid": "overdue dunning reminders late suspend",
  "/console/sales/renewals": "expire upcoming",
  "/console/sales": "packages services prices",
  "/console/plans": "packages limits space quota",
  "/console/sales/domains": "registrar tld openprovider opensrs",
  "/console/sales/vouchers": "coupons discount promo codes",
  "/console/sales/numbers": "reports income revenue mrr churn statistics",
  "/console/sales/books": "accounting datev export tax office oss",
  "/console/sales/seller": "company address firm legal",
  "/console/sales/ways-to-pay": "stripe card sepa bank gateway",
  "/console/sales/taxes": "vat gst sales tax rates",
  "/console/sales/terms": "legal agreement privacy contract",
  "/console/support": "helpdesk questions inbox",
  "/console/support/numbers": "statistics satisfaction",
  "/console/reports": "phishing spam complaint dsa",
  "/console/answers": "knowledge base faq docs",
  "/console/answers/news": "announcements",
  "/console/answers/status": "incident outage maintenance downtime",
  "/console/servers": "nodes machines disk memory load",
  "/console/advice": "security warnings holes scan",
  "/console/guard": "fail2ban banned blocked ip brute force firewall",
  "/console/updates": "upgrade version release",
  "/console/settings": "configuration",
  "/console/staff": "team roles permissions admins employees",
  "/console/brands": "white label logo colour name",
  "/console/programs": "api keys webhooks integration",
  "/console/audit": "audit log history who did activity",
  "/console/jobs": "queue background tasks",
  // A customer's.
  sites: "websites web pages wordpress",
  email: "mail mailboxes forwarding spam webmail",
  domains: "dns zone records nameserver mx txt spf cname renew transfer registrar whois holder",
  apps: "node python docker containers cron jobs workers catalogue install",
  databases: "mysql mariadb postgresql phpmyadmin sql",
  files: "ftp sftp ssh terminal upload file manager",
  backups: "restore copies undo",
  security: "malware virus scan",
  use: "space disk memory limits quota upgrade",
  lately: "history log activity who changed",
  "/panel": "home overview",
  "/panel/products": "subscriptions contract cancel plan services",
  "/panel/domains": "renew transfer registrar whois",
  "/panel/bills": "invoices pay payments next owe overdue",
  "/panel/people": "users team members access invite",
  "/panel/programs": "api keys",
  "/panel/help": "support tickets contact",
};

const wordsFor = (to: string) => pageWords[to] ?? pageWords[to.split("/").at(-1) ?? ""];

const page = (label: string, icon: LucideIcon, to: string, hint = "page", words = wordsFor(to)) =>
  ({ id: `page ${to}`, kind: "Go to", label, icon, hint, words, to }) satisfies Entry;

/** The pages of the menu, with those that stand above others as tabs. Who does not have one there does not find it. */
export function pagesOf(groups: NavGroup[]): Entry[] {
  return groups.flatMap((g) =>
    g.entries.flatMap((e) =>
      (e.tabs ?? [e]).map((t) =>
        page(t.label, e.icon, t.to, t.label === e.label ? "page" : `page, under ${e.label}`),
      ),
    ),
  );
}

/** What else is on a page of its own in a project, and in no menu. */
export const quietPages = (projectId: string): Entry[] => [
  page("Plan and use", Gauge, `/panel/projects/${projectId}/use`),
  page("What happened lately", History, `/panel/projects/${projectId}/lately`),
];

const partWords: Partial<Record<SitePart, string>> = {
  address: "domain https certificate ssl tls www",
  runs: "php version memory upload limit",
  updates: "automatic auto update night plugins themes smart safe",
  visitors: "password protect lock private coming soon",
  redirects: "301 redirect forward",
  filter: "waf firewall attacks rules",
  answers: "404 error page headers cors hsts",
  apps: "proxy route path",
  care: "login wordpress brute force watch",
  speed: "cache slow performance empty clear purge",
  requests: "traffic visitors statistics analytics",
  logs: "errors access log debug",
  changes: "staging push live publish compare",
  "kept-mail": "staging email sent test",
};

export const siteAt = (site: Pick<Site, "projectId" | "name">, part?: string) =>
  `/panel/projects/${site.projectId}/sites/${site.name}${part ? `/${part}` : ""}`;

/** The pages about one site: by its name, or as "its" where one is with that site already. */
export const sitePages = (
  site: Pick<Site, "projectId" | "name" | "copy" | "wordpress">,
  own = false,
): Entry[] =>
  partsOf(site).map((p) => ({
    ...page(
      own ? p.label : `${p.label} of ${site.name}`,
      Settings,
      siteAt(site, p.id),
      "page",
      partWords[p.id] ?? "",
    ),
    ...(!own && { of: site.name }),
  }));

/** What can be done with a site. into leads into its WordPress, in a new tab. */
export function siteDoings(
  site: Site,
  { canManage, own = false, into }: { canManage: boolean; own?: boolean; into: () => void },
): Entry[] {
  const it = own ? "it" : site.name;
  const address = addressOf(site);
  return [
    ...(canManage && site.wordpress && !site.installation
      ? [
          {
            id: `wordpress ${site.id}`,
            kind: "Do",
            label: `Edit ${it} in WordPress`,
            icon: Pencil,
            hint: "a new tab",
            words: "write page post dashboard wp-admin login",
            run: into,
          } satisfies Entry,
        ]
      : []),
    ...(address
      ? [
          {
            id: `open ${site.id}`,
            kind: "Do",
            label: `Open ${it}`,
            icon: Eye,
            hint: "as visitors see it",
            words: "view look visit website",
            to: `https://${address}/`,
          } satisfies Entry,
        ]
      : []),
    ...doing(
      canManage && {
        label: `Take ${it} back to an earlier day`,
        icon: History,
        to: `/panel/projects/${site.projectId}/backups`,
        hint: "it says first what is lost",
        words: "restore undo backup yesterday broken hacked",
      },
    ),
    ...doing(
      canManage &&
        site.wordpress &&
        !site.installation &&
        !site.copy && {
          label: `Make a copy of ${it}`,
          icon: Copy,
          to: siteAt(site),
          hint: "to try something where nobody sees it",
          words: "staging test clone duplicate theme update safely",
          asked: { show: "Try it on a copy first" },
        },
    ),
    ...doing(
      canManage &&
        !!site.copy?.ofSiteId &&
        !site.installation && {
          label: `Bring the changes ${own ? "" : `in ${site.name} `}to ${site.copy.ofSiteName}`,
          icon: ArrowLeftRight,
          to: siteAt(site, "changes"),
          hint: "you choose which",
          words: "staging push live publish deploy copy",
        },
    ),
    ...doing(
      canManage &&
        !site.copy && {
          label: own ? "Make new fast pages" : `Make new fast pages for ${site.name}`,
          icon: Gauge,
          to: siteAt(site, "speed"),
          hint: "visitors see a change at once",
          words: "cache empty clear purge",
        },
    ),
  ];
}

/** What people do in a project. mail is a domain of it with mail. */
export function projectDoings(
  projectId: string,
  { canManage, mail }: { canManage: boolean; mail?: string },
): Entry[] {
  if (!canManage) return [];
  const at = (section: string) => `/panel/projects/${projectId}/${section}`;
  const all: Doing[] = [
    {
      label: "Add a mailbox",
      icon: Mail,
      to: at("email"),
      hint: mail,
      words: "email address new create account",
      add: { what: "mailbox", projectId },
    },
    {
      label: "Forward an address to somebody",
      icon: ArrowLeftRight,
      // Before that, there has to be a domain with mail.
      to: at(mail ? "email/new-address" : "email"),
      words: "email mail send on alias redirect copy",
      ...(mail && { asked: { open: "mail", which: mail } }),
    },
    {
      label: "Bring mailboxes from another provider",
      icon: ArrowLeftRight,
      to: at(mail ? "email/from-a-list" : "email"),
      hint: "a few minutes",
      words: "email import migrate gmail imap fetch move",
    },
    {
      label: "Add a site",
      icon: AppWindow,
      to: at("new-site"),
      hint: "about a minute",
      words: "website wordpress new create page",
      asked: { open: "site", show: "New site" },
    },
    {
      label: "Add a shop",
      icon: ShoppingBag,
      to: at("new-site/shop"),
      hint: "about a minute",
      words: "website woocommerce wordpress store sell goods new create",
      asked: { show: "New site" },
    },
    {
      label: "Add an app",
      icon: Boxes,
      to: at("apps"),
      words:
        "install wordpress nextcloud catalogue new docker compose container node worker cron job",
      asked: { open: "app" },
    },
    {
      label: "Add a domain",
      icon: Globe,
      to: at("domains"),
      words: "dns new create zone",
      add: { what: "domain", projectId },
    },
    {
      label: "Add a database",
      icon: Database,
      to: at("databases"),
      words: "mysql mariadb postgresql new create user",
      add: { what: "database", projectId },
    },
    { label: "Upload files", icon: Upload, to: at("files"), words: "ftp file manager send" },
    {
      label: "Open a terminal",
      icon: SquareTerminal,
      to: at("files/ways"),
      words: "ssh shell console command line",
      asked: { show: "Command line" },
    },
    {
      label: "Let a program in by SSH or SFTP",
      icon: KeyRound,
      to: at("files/ways"),
      words: "ftp key filezilla cyberduck connect access",
      asked: { show: "With a key (SSH and SFTP)" },
    },
    {
      label: "Download a backup",
      icon: Download,
      to: at("backups"),
      words: "save copy export take along",
    },
    {
      label: "Look for harmful files",
      icon: Shield,
      to: at("security"),
      words: "malware virus hacked scan infected",
    },
  ];
  return all.flatMap(doing);
}

/** What a customer does besides their projects. */
export function ownDoings({
  asks,
  pays,
  invites,
}: {
  /** Whether they can ask for help here. */
  asks: boolean;
  /** Whether they pay for something, or could. */
  pays: boolean;
  invites: boolean;
}): Entry[] {
  return [
    ...doing(
      asks && {
        label: "Ask for help",
        icon: MessageCircle,
        to: "/panel/help",
        words: "support ticket question problem contact write",
        asked: { open: "question", show: "Ask for help" },
      },
    ),
    ...doing(
      pays && {
        label: "Give another card",
        icon: CreditCard,
        to: "/panel/bills",
        words: "pay credit card bank account sepa payment method change bills",
        asked: { show: "How you pay" },
      },
    ),
    ...doing(
      pays && {
        label: "Change the name or address on your bills",
        icon: ReceiptText,
        to: "/panel/bills",
        words: "billing details vat tax number company firm invoice language email copies",
        asked: { show: "What your bills say" },
      },
    ),
    ...doing(
      pays && {
        label: "Order something more",
        icon: ShoppingCart,
        to: "/panel/order",
        words: "buy add upgrade product extra domain",
      },
    ),
    ...doing(
      pays && {
        label: "Take another plan",
        icon: Package,
        to: "/panel/products",
        words: "upgrade downgrade larger smaller bigger more space change contract",
      },
    ),
    ...doing(
      pays && {
        label: "Cancel something",
        icon: Package,
        to: "/panel/products",
        words: "end stop contract subscription terminate withdraw",
      },
    ),
    ...doing(
      invites && {
        label: "Let somebody in",
        icon: UserPlus,
        to: "/panel/people",
        words: "invite user add another colleague access team developer guest",
        asked: { open: "person" },
      },
    ),
    ...doing({
      label: "Add a passkey",
      icon: KeyRound,
      to: "/panel/account",
      words: "sign in password login device security key",
      asked: { show: "How you sign in" },
    }),
  ];
}

/** What whoever looks after customers does: the host's staff, or the people of a reseller. */
export function hostDoings({
  can,
  staff,
  customers,
  sells,
  support,
  waits,
}: {
  can: (permission: PermissionName) => boolean;
  /** They work for the host. */
  staff: boolean;
  customers: boolean;
  sells: boolean;
  support: boolean;
  /** What waits longest at the desk, and since when. */
  waits?: { to: string; hint?: string };
}): Entry[] {
  const nodes = staff && can(Permission.NodesManage);
  const sales = sells && can(Permission.SalesManage);
  const all: (Doing | false)[] = [
    customers &&
      can(Permission.CustomersManage) && {
        label: "Add a customer",
        icon: UserPlus,
        to: "/console/customers",
        hint: "with an invitation",
        words: "client new create user",
        asked: { open: "customer" },
      },
    support &&
      can(Permission.SupportAnswer) && {
        label: "Answer whoever waits longest",
        icon: MessagesSquare,
        to: waits?.to ?? "/console/support",
        hint: waits?.hint,
        words: "ticket support reply customer",
      },
    support &&
      can(Permission.SupportAnswer) && {
        label: "Write to a customer",
        icon: Pencil,
        to: "/console/customers",
        hint: "choose to whom",
        words: "ticket email message contact",
      },
    sales && {
      label: "Write a bill",
      icon: ReceiptText,
      to: "/console/sales/bills",
      hint: "choose for whom",
      words: "invoice new create",
      asked: { open: "whose-bill" },
    },
    can(Permission.ProjectsManage) && {
      label: "Add a project",
      icon: FolderOpen,
      to: "/console/accounts",
      words: "hosting account new create cpanel",
      asked: { show: "Create an account" },
    },
    sales && {
      label: "Add a product",
      icon: Tag,
      to: "/console/sales/products/new",
      words: "new create package price sell",
      asked: { show: "New product" },
    },
    customers &&
      can(Permission.PlansManage) && {
        label: "Add a plan",
        icon: Tag,
        to: "/console/plans",
        words: "new create package limits",
        asked: { show: "New plan" },
      },
    sales && {
      label: "Make a voucher",
      icon: Tag,
      to: "/console/sales/vouchers",
      words: "coupon discount promo code new create",
      asked: { open: "voucher" },
    },
    nodes && {
      label: "Let an address in again",
      icon: Shield,
      to: "/console/guard",
      words: "unban unblock ip banned locked out guard",
    },
    nodes && {
      label: "Never shut out an address",
      icon: Shield,
      to: "/console/guard",
      hint: "for your own office",
      words: "whitelist allow ip guard ban",
      asked: { open: "never" },
    },
    nodes && {
      label: "Add a server",
      icon: Server,
      to: "/console/servers",
      words: "node join new machine",
      asked: { open: "server" },
    },
    nodes && {
      label: "Bring accounts from another server",
      icon: ArrowLeftRight,
      to: "/console/moves",
      words: "migrate transfer cpanel import whm cpmove",
    },
    staff &&
      can(Permission.StaffManage) && {
        label: "Let somebody else work here",
        icon: Users,
        to: "/console/staff",
        words: "invite staff team employee admin role add",
        asked: { open: "person" },
      },
    staff &&
      support &&
      can(Permission.AnswersManage) && {
        label: "Say that something does not work",
        icon: Megaphone,
        to: "/console/answers/status",
        words: "status page incident outage maintenance announce",
      },
    staff &&
      can(Permission.SettingsManage) && {
        label: "Set how emails are sent",
        icon: Settings,
        to: "/console/settings",
        words: "smtp mail server sender relay settings",
        asked: { show: "Email" },
      },
    staff &&
      can(Permission.SettingsManage) && {
        label: "Set where backups are kept",
        icon: Settings,
        to: "/console/settings",
        words: "s3 bucket storage place settings",
        asked: { show: "Backups" },
      },
    staff &&
      can(Permission.SettingsManage) && {
        label: "Set the names of the servers and the panel",
        icon: Settings,
        to: "/console/settings",
        words: "hostname domain address nameserver identity settings time zone",
        asked: { show: "This installation" },
      },
  ];
  return all.flatMap(doing);
}

const guide = (file: string, title: string, words = "") => ({ file, title, words });

/** The guides for whoever runs a server, by their files in docs/admin. */
export const guides = [
  guide("first-server.md", "Your first server", "install begin start"),
  guide("installation.md", "Install Innkeeper", "install server ubuntu almalinux"),
  guide(
    "first-administrator.md",
    "Create the first administrator and sign in",
    "sign in passkey setup link",
  ),
  guide("setup-and-settings.md", "Setup and Settings"),
  guide("servers.md", "Servers", "node add remove"),
  guide("customers.md", "Customers, their people and guests", "client invite look as"),
  guide("first-customer.md", "Your first customer"),
  guide("first-sale.md", "Your first sale", "shop sell stripe"),
  guide("hosting-accounts.md", "Hosting accounts", "project limits"),
  guide("adding-a-site.md", "Adding a site", "new wordpress shop files zip folder website"),
  guide("plans.md", "Plans", "package limits fair share"),
  guide("disk-limits.md", "Disk limits", "quota full"),
  guide("overview.md", "The overview", "first page numbers beginning checklist"),
  guide("what-needs-you.md", "What needs you", "before a disk is full lamp list"),
  guide("backups.md", "Backups", "restore bucket s3"),
  guide(
    "recovery.md",
    "Innkeeper's own backup, and the recovery kit",
    "disaster rebuild recovery kit",
  ),
  guide("updates.md", "Updates", "upgrade version"),
  guide("apache-and-php.md", "Apache and PHP", "version extensions logs"),
  guide("page-cache.md", "The page cache", "cache speed"),
  guide("site-rules.md", "Rules for a site, and the filter for attacks", "redirect waf"),
  guide("wordpress.md", "WordPress in the panel", "plugins update sign in"),
  guide("app-catalogue.md", "The app catalogue"),
  guide("container-apps.md", "Container apps", "docker compose"),
  guide("processes.md", "Apps, workers and scheduled jobs", "node python cron"),
  guide("databases.md", "Databases", "mysql mariadb postgresql phpmyadmin"),
  guide("ssh-and-files.md", "SSH, files and the terminal", "sftp key upload"),
  guide("ftp.md", "FTP"),
  guide("domains.md", "Domains and DNS", "zone nameserver dnssec"),
  guide("mail.md", "Email", "email mailbox spam dkim spf dmarc"),
  guide("monitoring.md", "Monitoring", "alert numbers page views down"),
  guide("firewall.md", "The firewall", "port open"),
  guide("guard.md", "Guard", "ban brute force fail2ban"),
  guide("harmful-files.md", "Harmful files", "malware virus scan"),
  guide("advice.md", "Advice", "security holes"),
  guide("staff-and-roles.md", "Staff, roles and account security", "permission team"),
  guide("support.md", "Support", "ticket"),
  guide("help-pages.md", "Help pages", "knowledge base"),
  guide("news.md", "News", "announcement"),
  guide("status-page.md", "Status page", "incident"),
  guide("products-and-prices.md", "Products and prices"),
  guide("shop.md", "The shop", "order checkout"),
  guide("bills.md", "Bills and payments", "invoice"),
  guide("late-bills.md", "When somebody does not pay", "dunning reminder overdue"),
  guide("cards.md", "Cards and other ways to pay", "stripe sepa"),
  guide("renewals.md", "Renewals and endings"),
  guide("taxes.md", "Taxes", "vat"),
  guide("numbers.md", "Numbers", "income report"),
  guide("suspending.md", "Suspend a project", "stop"),
  guide("reports.md", "Reports of others", "phishing"),
  guide("selling-domains.md", "Selling domains", "registrar"),
  guide("brands.md", "Brands", "white label"),
  guide("resellers.md", "Resellers"),
  guide("resellers-who-sell.md", "Resellers who sell"),
  guide("several-firms.md", "Several firms on one server"),
  guide("programs.md", "Programs", "api"),
  guide("webhooks.md", "Webhooks"),
  guide("moving-here.md", "Move accounts here from cPanel", "cpanel migrate"),
  guide(
    "moving-a-server.md",
    "Bring the accounts of a running cPanel server here",
    "cpanel whm migrate",
  ),
  guide("moving-your-business.md", "Move your business here", "whmcs cpanel migrate"),
  guide("whmcs.md", "Sell in WHMCS what runs here", "module"),
  guide("leaving-whmcs.md", "Leaving WHMCS", "import"),
  guide("cpanel-archives.md", "Checking a cPanel account archive", "cpmove"),
  guide("the-menu.md", "The menu"),
  guide("find-or-do.md", "Find or do", "search ctrl k keyboard"),
  guide("first-pages.md", "What a customer sees first"),
  guide("assistant.md", "Ask an AI", "ai"),
  guide("background-jobs.md", "Background jobs", "queue"),
  guide("edge.md", "The edge", "https certificate proxy caddy nginx"),
  guide("cpanel-form.md", "Helping Innkeeper to read your cPanel archives", "report"),
  guide("whmcs-form.md", "Helping Innkeeper to read your WHMCS database", "report"),
];

const guidesAt = "https://github.com/yacineoualid/innkeeper/blob/main/docs/admin/";

export const guideEntries: Entry[] = guides.map((g) => ({
  id: `guide ${g.file}`,
  kind: "Read",
  label: g.title,
  icon: BookOpen,
  hint: "guide",
  words: g.words,
  to: guidesAt + g.file,
}));

/** All of them, for whoever finds none by its name. */
export const allGuides = guidesAt;
