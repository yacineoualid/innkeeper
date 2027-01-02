// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { durationFromMs, TimestampSchema } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  AccountState,
  AlertKind,
  type AlertSchema,
  BackupFileType,
  BackupKind,
  BackupService,
  BackupState,
  CatalogService,
  DatabaseEngine,
  DatabasePreset,
  DatabaseService,
  DatabaseState,
  DnsRecordSchema,
  DomainSchema,
  FakesAdvice,
  FileService,
  FileType,
  WordPressHoleGrade as Grade,
  HostingService,
  InstallationState,
  LimitKind,
  type ListSitesResponse,
  ListSitesResponseSchema,
  MailRecordPurpose,
  MailRecordState,
  MailService,
  MailState,
  MailUse,
  MessageState,
  MonitorService,
  PageViewSpan,
  PathRouteSchema,
  PlanService,
  type Restore,
  RestoreSchema,
  RestoreState,
  type Site,
  SiteCopySchema,
  SiteInstallationSchema,
  SiteKind,
  SitePicture,
  SiteSchema,
  SiteService,
  SiteState,
  UnpackingState,
  WordPressHoleUse as Use,
  WordPressHoleUser as User,
  type WordPressCare,
  WordPressChangeKind,
  WordPressChangeState,
  WordPressFaultKind,
  type WordPressHoleSchema,
  type WordPressHolesSchema,
  WordPressJobKind,
  WordPressJobState,
  WordPressService,
  WordPressTriedKind,
  WordPressTriedState,
  type WordPressTriedUpdateSchema,
  WordPressTryOutcome,
  type WordPressTrySchema,
  WordPressTryState,
} from "@innkeeper/api";
import {
  ago,
  type CustomerOfHouse,
  customers,
  day,
  GB,
  hour,
  limitsOf,
  MB,
  minute,
  night,
  planOf,
  plans,
  servers,
  wave,
} from "../house.ts";
import { type Made, made } from "../transport.ts";
import { asCustomer, visitor } from "../visitor.ts";
import { alias, domains } from "./domains.ts";
import { filesHere, listed, unpackedInto, ways } from "./files.ts";
import { owner, staff } from "./people.ts";

/** Whose projects the visitor sees. */
const mine = () => {
  const c = asCustomer();
  return c ? [c] : customers;
};

const account = (c: CustomerOfHouse) => {
  const plan = planOf(c.plan);
  return {
    id: c.project,
    name: c.project,
    uid: 20_001 + customers.indexOf(c),
    home: `/home/${c.project}`,
    nodeId: c.server,
    nodeName: c.server,
    limits: {
      cpuPercent: plan.cpu,
      memoryBytes: BigInt(plan.memory) * GB,
      processes: 200,
      diskBytes: BigInt(plan.gb) * GB,
    },
    state: AccountState.READY,
    createdAt: ago(c.days * day + 2 * hour),
    updatedAt: ago(c.days * day),
    disk: {
      usedBytes: BigInt(c.usedMb) * MB,
      files: 41_200n,
      filesLimit: 1_000_000n,
      at: ago(12 * minute),
    },
    diskLimited: true,
    customerId: c.id,
    customerName: c.name,
    permissions: visitor() === "jonas" ? staff : owner,
    planId: c.plan,
    planName: plan.name,
  };
};

/** A site with WordPress, at a name of the customer's domain, or at none yet. */
const site = (
  c: CustomerOfHouse,
  name: string,
  {
    domain = `${c.id}.example`,
    days = c.days,
    color = "#9F1D35",
    picture = SitePicture.LETTER,
    ...more
  }: { domain?: string; days?: number } & Pick<
    MessageInitShape<typeof SiteSchema>,
    "color" | "picture" | "locked" | "wordpress" | "kind"
  > = {},
): Site =>
  create(SiteSchema, {
    id: `${c.project}-${name}`,
    projectId: c.project,
    projectName: c.project,
    name,
    kind: SiteKind.PHP,
    domains: domain
      ? [
          {
            name: domain,
            primary: true,
            certificateNotAfter: ago(-62 * day),
            certificateIssuer: "Let's Encrypt",
            zone: `${c.id}.example`,
            zoneUsed: true,
            zoneRecords: true,
          },
        ]
      : [],
    documentRoot: `/home/${c.project}/sites/${name}/public`,
    state: SiteState.READY,
    createdAt: ago(days * day),
    previewDomain: `${name}-${c.project}.203-0-113-10.sslip.io`,
    phpVersion: "8.4",
    phpSettings: { memoryLimitMib: 256, uploadMaxMib: 64, maxExecutionSeconds: 60 },
    cacheSeconds: 60,
    wordpress: true,
    color,
    picture,
    ...more,
  });

/** Anna's shop has a second domain, which leads on to the first. */
function withAlias(s: Site): Site {
  const [main] = s.domains;
  if (main) {
    s.domains.push(
      create(DomainSchema, {
        ...main,
        name: alias,
        zone: alias,
        primary: false,
        redirectTo: main.name,
      }),
    );
  }
  return s;
}

/** How often somebody opened a page of the site with that number, in so many steps of days. */
const viewsIn = (site: number, steps: number, days: number) =>
  Array.from({ length: steps }, (_, i) =>
    Math.round((days * wave(i + site * 2, 118, 60)) / (1 + site * 0.9)),
  );

/** The day with which a step begins that is so many steps back. */
function firstDay(back: number, days: number): string {
  const now = new Date();
  const at =
    days === 30
      ? Date.UTC(now.getFullYear(), now.getMonth() - back, 1)
      : Date.UTC(now.getFullYear(), now.getMonth(), now.getDate() - back * days);
  return new Date(at).toISOString().slice(0, 10);
}

/** Changes one that is there. */
function change(id: string, now: Partial<Site>) {
  for (const [project, all] of sites) {
    sites.set(
      project,
      all.map((s) => (s.id === id ? { ...s, ...now } : s)),
    );
  }
  return {};
}

/** How many nights a project is there. */
const ageOf = (project: string) => customers.find((c) => c.project === project)?.days ?? 0;

/** The address of the server, to which a domain leads that is here. */
const here = "203.0.113.10";

/** What is being made, and how often somebody looked at it: it goes a step on each time. */
const being = new Map<string, { app?: string; looked: number }>();

/** Puts another one there, which is made then: at once if it is only a place for files. */
function add(projectId: string, name: string, domain: string, app?: string) {
  const c = customers.find((x) => x.project === projectId);
  if (!c) throw new ConnectError("There is no such project.", Code.NotFound);
  const next = site(c, name, {
    domain,
    days: 0,
    picture: SitePicture.DOOR,
    wordpress: !!app?.startsWith("WordPress"),
  });
  next.state = SiteState.WAITING;
  for (const d of next.domains) {
    const elsewhere = !d.name.endsWith(`${c.id}.example`);
    d.certificateNotAfter = undefined;
    d.certificateIssuer = "";
    if (!elsewhere) continue;
    d.zone = "";
    d.zoneUsed = false;
    d.zoneRecords = false;
    next.dnsRecords = [d.name, `www.${d.name}`].map((n) =>
      create(DnsRecordSchema, { name: n, type: "A", value: here }),
    );
  }
  being.set(next.id, { app, looked: 0 });
  sites.set(projectId, [...(sites.get(projectId) ?? []), next]);
  return step(next.id);
}

/** The updates that are being tried, by site, with how often somebody has looked, and how each site's are cared for. */
const tries = new Map<
  string,
  { looked: number; at: ReturnType<typeof ago>; wanted: readonly string[] }
>();
/** Sites that wait for their turn to be updated, and plugins that somebody has turned off. */
const turns = new Set<string>();
const off = new Set<string>();
const closing = { everywhere: false };
const care = new Map<string, WordPressCare>();

const hole = (cve: string, h: MessageInitShape<typeof WordPressHoleSchema>) => ({
  cve: `CVE-2026-${cve}`,
  ...h,
});
/** The known holes in the old shop (ADR-0089): one that anybody can use, and others. */
const known = {
  forms: {
    grade: Grade.NOW,
    updateCloses: true,
    holes: [
      hole("48101", { grade: Grade.NOW, who: User.ANYONE, what: Use.FILES, points: 9.1 }),
      hole("48102", {
        grade: Grade.SOON,
        who: User.ANYONE,
        what: Use.SCRIPTS,
        points: 7.1,
        click: true,
      }),
    ],
  },
  shop: {
    grade: Grade.SOON,
    updateCloses: true,
    holes: [hole("48210", { grade: Grade.SOON, who: User.WRITER, what: Use.SCRIPTS, points: 6.4 })],
  },
  slides: {
    grade: Grade.SOON,
    holes: [hole("48333", { grade: Grade.SOON, who: User.LOGIN, what: Use.RIGHTS, points: 5.4 })],
  },
} satisfies Record<string, MessageInitShape<typeof WordPressHolesSchema>>;

/** What a site's WordPress is made of: the shop is old, and all others are not. */
function partsOfSite(siteId: string) {
  const old = siteId.endsWith("shop");
  const made = old && (tries.get(siteId)?.looked ?? 0) > 6;
  const forms = made || !old;
  const core = made && (tries.get(siteId)?.wanted.length ?? 0) > 1;
  return { old, forms, core: core || !old };
}

/** A try of three updates: two are good, and the new WooCommerce breaks the checkout. */
function tryOf(siteId: string): MessageInitShape<typeof WordPressTrySchema> | undefined {
  const t = tries.get(siteId);
  if (!t) return undefined;
  t.looked++;
  const going = (state: WordPressTryState, message: string) => ({
    state,
    message,
    startedAt: t.at,
    askedBy: "Anna Berg",
  });
  if (t.looked < 3) return going(WordPressTryState.COPYING, "Copying the files, 364 MiB.");
  if (t.looked < 5) return going(WordPressTryState.TRYING, "Trying all of the updates together.");
  if (t.looked < 6) return going(WordPressTryState.TRYING, "Trying WooCommerce 11.2.");
  if (t.looked < 7) return going(WordPressTryState.UPDATING, "");
  const good = WordPressTriedState.GOOD;
  return {
    state: WordPressTryState.ENDED,
    outcome: WordPressTryOutcome.UPDATED,
    startedAt: t.at,
    endedAt: ago(0),
    askedBy: "Anna Berg",
    updates: (
      [
        {
          kind: WordPressTriedKind.CORE,
          name: "",
          title: "WordPress",
          from: "7.0",
          to: "7.0.1",
          state: good,
        },
        {
          kind: WordPressTriedKind.PLUGIN,
          name: "woocommerce",
          title: "WooCommerce",
          from: "11.1",
          to: "11.2",
          state: WordPressTriedState.WORSE,
          worse: [
            {
              path: "/checkout/",
              title: "Checkout",
              faults: [{ kind: WordPressFaultKind.FAILS, was: 200, is: 500 }],
            },
          ],
        },
        {
          kind: WordPressTriedKind.PLUGIN,
          name: "contact-form-7",
          title: "Contact Form 7",
          from: "6.4",
          to: "6.5",
          state: good,
        },
      ] satisfies MessageInitShape<typeof WordPressTriedUpdateSchema>[]
    ).filter((u) => t.wanted.includes(u.name)),
    pages: [
      { path: "/", title: "Home", msBefore: 210, msAfter: 190 },
      { path: "/shop/", title: "Shop", msBefore: 260, msAfter: 250 },
      { path: "/checkout/", title: "Checkout", msBefore: 310, msAfter: 300 },
      { path: "/contact/", title: "Contact", msBefore: 180, msAfter: 170 },
    ],
  };
}

/** What the server says while it makes a copy of a site. */
const copying = [
  "Copying the files, 364 MiB.",
  "Copying the database, 95 MiB.",
  "Changing the address from annas-tulips.example to brave-otter.nordlicht.example.",
];

/** Puts a copy of a site beside it (ADR-0087). */
function addCopy(of: Site) {
  const names = allSites().map((s) => s.name);
  const name =
    [`${of.name}-copy`, `${of.name}-copy-2`, `${of.name}-copy-3`].find((n) => !names.includes(n)) ??
    "";
  const made = add(of.projectId, name, "", "WordPress");
  if (!made) return undefined;
  change(made.id, {
    locked: true,
    previewDomain: "brave-otter.nordlicht.example",
    copy: create(SiteCopySchema, { ofSiteId: of.id, ofSiteName: of.name }),
  });
  return allSites().find((s) => s.id === made.id);
}

/** What the copies have kept, and what was changed in them, until it was brought. */
const mailOf = (live: Site) => [
  {
    id: "1798880000-aaaaaaaaaaaa",
    heldAt: ago(20 * minute),
    from: `Anna's Tulips <shop@${live.domains[0]?.name}>`,
    to: ["bea@example.net"],
    subject: "Your order #1042 has been received",
    text: "Hello Bea,\n\nthank you for your order. We send it tomorrow.\n\n20 tulips, red: €24.00\n\nSee your order (https://annas-tulips.example/my-account/view-order/1042)",
  },
  {
    id: "1798870000-bbbbbbbbbbbb",
    heldAt: ago(50 * minute),
    from: "",
    to: ["anna@annas-tulips.example"],
    subject: "[Anna's Tulips] New order: #1042",
    text: "You have a new order from Bea Lind.",
    attachments: ["order-1042.pdf"],
  },
];
const brought = new Map<string, { looked: number; at: ReturnType<typeof ago> }>();
const liveOf = (id: string): Site => {
  const copy = allSites().find((s) => s.id === id)?.copy;
  const live = allSites().find((s) => s.id === copy?.ofSiteId);
  if (!live) throw new ConnectError("This is no copy.", Code.FailedPrecondition);
  return live;
};
const gone = new Set<string>();
const changed = [
  {
    id: "core",
    kind: WordPressChangeKind.CORE,
    title: "WordPress",
    state: WordPressChangeState.CHANGED,
    fromVersion: "7.0",
    toVersion: "7.0.1",
    count: 212,
    names: ["wp-admin/about.php", "wp-includes/version.php"],
  },
  {
    id: "theme:meadow",
    kind: WordPressChangeKind.THEME,
    title: "Meadow",
    state: WordPressChangeState.ADDED,
    toVersion: "1.4",
    count: 48,
    turnedOn: true,
    names: ["wp-content/themes/meadow/style.css"],
  },
  {
    id: "plugin:woocommerce",
    kind: WordPressChangeKind.PLUGIN,
    title: "WooCommerce",
    state: WordPressChangeState.CHANGED,
    fromVersion: "11.1",
    toVersion: "11.2",
    count: 380,
    names: ["wp-content/plugins/woocommerce/woocommerce.php"],
  },
  {
    id: "look",
    kind: WordPressChangeKind.LOOK,
    state: WordPressChangeState.CHANGED,
    count: 5,
    names: ["theme_mods_meadow", "sidebars_widgets"],
  },
  {
    id: "post:12",
    kind: WordPressChangeKind.POST,
    type: "page",
    title: "Opening hours",
    state: WordPressChangeState.CHANGED,
    liveChanged: true,
  },
  {
    id: "post:2001",
    kind: WordPressChangeKind.POST,
    type: "page",
    title: "Spring sale",
    state: WordPressChangeState.ADDED,
  },
  {
    id: "pictures",
    kind: WordPressChangeKind.PICTURES,
    state: WordPressChangeState.ADDED,
    count: 6,
    names: ["wp-content/uploads/2027/01/spring.jpg"],
  },
  {
    id: "settings",
    kind: WordPressChangeKind.SETTINGS,
    state: WordPressChangeState.CHANGED,
    count: 3,
    names: ["woocommerce_email_base_color", "woocommerce_feature_email_improvements_enabled"],
  },
];

/** Has what is being made go a step on. */
function step(id: string): Site | undefined {
  const is = being.get(id);
  const now = allSites().find((s) => s.id === id);
  if (!is || !now) return now;
  is.looked++;
  const { copy } = now;
  const says = (copy ? copying : ["Downloading WordPress.", "Setting up WordPress."])[
    is.looked - 2
  ];
  const installs = is.app !== undefined && (is.looked < 2 || says !== undefined);
  change(id, {
    state: is.looked < 2 ? SiteState.WAITING : SiteState.READY,
    locked: installs || !!copy,
    ...(copy && !installs && { copy: { ...copy, madeAt: ago(0) } }),
    installation: installs
      ? create(SiteInstallationSchema, {
          appName: is.app,
          state: says ? InstallationState.RUNNING : InstallationState.WAITING,
          message: says ?? "",
        })
      : undefined,
  });
  if (is.looked >= 2 && !installs) being.delete(id);
  return allSites().find((s) => s.id === id);
}

/** Sites of files in which nothing is yet, and those into which some are being unpacked. */
const empty = new Set<string>();
const unpacked = new Map<string, number>();

/** Whether a folder is that of a site in which nothing is yet. */
const isEmpty = (path: string) =>
  [...empty].some((id) => `${path}/`.includes(`/${allSites().find((s) => s.id === id)?.name}/`));

/** Which nights' backups there are: a week of them, then four weeks, and six months. */
const kept = [0, 1, 2, 3, 4, 5, 6, 11, 18, 25, 32, 61, 92, 122, 153, 183];

/** Whether a site's domain leads here. */
const leadsHere = (s: Site) => s.dnsRecords.length === 0;

/** The sites that do not work. */
export const down = new Set(["cafe-lumen-website", "studio-kern-vogel-fotografie"]);

/** The backups of Anna have plain IDs, as they are in addresses. All others say whose they are. */
const backupOf = (project: string, night: number) =>
  project === "annas-tulips" ? `b${night}` : `b${night}@${project}`;
const projectOf = (backup: string) => backup.split("@")[1] ?? "annas-tulips";
const restores: { project: string; restore: Restore }[] = [];

const sites = new Map<string, Site[]>(
  customers.map((c, i) => [
    c.project,
    i === 0
      ? [
          withAlias(site(c, "shop", { color: "#B4304A", picture: SitePicture.PAGE })),
          site(c, "journal", {
            domain: `journal.${c.id}.example`,
            color: "#2F6B4F",
            picture: SitePicture.PAGE,
          }),
        ]
      : c.id === "atelier-nova"
        ? []
        : c.id === "studio-kern"
          ? clientsOf(c)
          : [
              site(c, "website", {
                picture: down.has(`${c.project}-website`) ? SitePicture.DOOR : SitePicture.PAGE,
              }),
            ],
  ]),
);

/** Sofia Kern makes websites for others, and looks after nine of them. */
function clientsOf(c: CustomerOfHouse): Site[] {
  const own = (name: string, color: string, more: Parameters<typeof site>[2] = {}) =>
    site(c, name, { domain: `${name}.example`, color, picture: SitePicture.PAGE, ...more });
  return [
    own("backstube-ehlers", "#8A5A2B"),
    own("bergmann-metall", "#455A64"),
    own("chor-am-kanal", "#6A4C93", { picture: SitePicture.DOOR, locked: true }),
    own("haus-am-deich", "#1F6F86"),
    // Its visitors book a day in an app of the studio's own.
    Object.assign(own("kern-studio", "#37474F", { wordpress: false, kind: SiteKind.STATIC }), {
      pathRoutes: [
        create(PathRouteSchema, {
          prefix: "/booking",
          processId: "p-booking",
          processName: "booking",
        }),
      ],
    }),
    own("lindenhof-hotel", "#2F6B4F"),
    own("puppentheater-nord", "#B4304A"),
    own("vogel-fotografie", "#5D4037", { picture: SitePicture.DOOR }),
    own("wochenmarkt-altona", "#33691E"),
  ];
}

export function sitesOf(id: string): ListSitesResponse {
  for (const s of sites.get(id) ?? []) step(s.id);
  return create(ListSitesResponseSchema, { sites: sites.get(id) ?? [] });
}

const allSites = () => [...sites.values()].flat();

/** What is wrong now, on all servers. */
const alerts: MessageInitShape<typeof AlertSchema>[] = [
  {
    id: "a1",
    kind: AlertKind.SITE,
    subject: "cafe-lumen.example",
    summary: "cafe-lumen.example answers with an error (500).",
    grave: true,
    beganAt: ago(41 * minute),
    nodeId: "fra-1",
    server: "fra-1",
    accountId: "cafe-lumen",
    project: "cafe-lumen",
    siteId: "cafe-lumen-website",
    site: "website",
  },
  {
    id: "a2",
    kind: AlertKind.DISK,
    subject: "/",
    summary: "The disk of fra-2 is 88% full.",
    beganAt: ago(9 * hour),
    nodeId: "fra-2",
    server: "fra-2",
  },
];

export const mailboxes = ["hello", "orders", "tom"].map((name, i) => ({
  id: `m-${name}`,
  domainId: "d-annas-tulips",
  address: `${name}@annas-tulips.example`,
  sizeBytes: 5n * GB,
  usedBytes: [820n, 1430n, 260n][i] as bigint,
  messages: [2104, 5120, 640][i] as number,
}));
for (const m of mailboxes) m.usedBytes *= MB;

/** What is let into a mailbox, each with a password of its own. */
const phones = (id: string) =>
  (id === "m-hello"
    ? [
        ["Anna's iPhone", 420, 0],
        ["Mac in the shop", 300, 1],
      ]
    : [["First password", 800, 2]]
  ).map(([name, made, used]) => ({
    id: `${id}-${name}`,
    name: `${name}`,
    createdAt: ago(Number(made) * day),
    lastUsedOn: new Date(Date.now() - Number(used) * day).toISOString().slice(0, 10),
  }));

const window_ = (steps: number, step: number) => ({
  from: ago(steps * step),
  until: ago(0),
  step: durationFromMs(step),
});

export function hosting(): Made[] {
  return [
    made(HostingService, {
      listAccounts: () => ({
        accounts: mine().map(account),
        servers:
          visitor() === "jonas"
            ? servers.map((s) => ({
                id: s.id,
                name: s.id,
                online: true,
                accounts: customers.filter((c) => c.server === s.id).length,
                diskLimited: true,
                memoryBytes: BigInt(s.memory) * GB,
              }))
            : [],
        defaultLimits: { cpuPercent: 100, memoryBytes: GB, processes: 200 },
        backedUp: true,
      }),
      createAccount: (r) => {
        const c = customers.find((x) => x.id === r.customerId);
        const next = {
          id: r.customerId || r.name,
          name: c?.name ?? r.name,
          owner: c?.owner ?? "",
          email: c?.email ?? "",
          plan: r.planId || "small",
          project: r.name,
          server: r.nodeId || "hel-1",
          days: 0,
          usedMb: 0,
        };
        if (c) Object.assign(c, next, { id: c.id });
        else customers.push(next);
        sites.set(r.name, []);
        return { account: account(c ?? next) };
      },
    }),
    made(PlanService, {
      listPlans: () => ({
        plans: plans.map((p) => ({
          id: p.id,
          name: p.name,
          description: p.description,
          limits: limitsOf(p),
          projects: customers.filter((c) => c.plan === p.id).length,
          createdAt: ago(1300 * day),
          updatedAt: ago(200 * day),
        })),
      }),
      readProjectLimits: (r) => {
        const c = customers.find((x) => x.project === r.projectId);
        if (!c) return {};
        const plan = planOf(c.plan);
        const used = new Map([
          [LimitKind.DISK_SPACE, BigInt(c.usedMb) * MB],
          [LimitKind.SITES, BigInt(sites.get(c.project)?.length ?? 0)],
          [LimitKind.MAILBOXES, BigInt(c.id === "annas-tulips" ? mailboxes.length : 1)],
        ]);
        return {
          limits: {
            planId: plan.id,
            planName: plan.name,
            planDescription: plan.description,
            limits: limitsOf(plan).map((l) => ({ ...l, used: used.get(l.kind) })),
            month: { since: ago(29 * day), sitesBytes: 38n * GB, programsBytes: GB },
          },
        };
      },
    }),
    made(SiteService, {
      listPhpVersions: () => ({
        versions: ["8.2", "8.3", "8.4", "8.5"].map((version, i) => ({
          version,
          securitySupported: true,
          securitySupportUntil: ago(-(i + 1) * 365 * day),
          isDefault: version === "8.4",
        })),
      }),
      listSites: (r) => sitesOf(r.projectId),
      createSite: (r) => {
        const made = add(r.projectId, r.name, r.domain);
        if (made) empty.add(made.id);
        return { site: made };
      },
      removeSite: (r) => {
        for (const [project, all] of sites) {
          sites.set(
            project,
            all.filter((s) => s.id !== r.id),
          );
        }
        return {};
      },
      lookAtName: (r) => {
        const c = customers.find((x) => x.project === r.projectId);
        const domain = r.domain.toLowerCase();
        const has = allSites().find((s) => s.domains.some((d) => d.name === domain));
        if (!/^[a-z0-9-]+(\.[a-z0-9-]+)+$/.test(domain)) {
          return { domain, problem: "enter a domain, such as example.com" };
        }
        if (has) {
          return {
            domain,
            site: has.projectId === r.projectId ? has.name : "",
            problem: `${domain} already belongs to a site`,
          };
        }
        const own = c && domain.endsWith(`${c.id}.example`);
        return own
          ? { domain, zone: `${c.id}.example`, leadsHere: true }
          : { domain, addresses: ["198.51.100.7"] };
      },
      askSite: (r) => {
        const s = allSites().find((x) => x.id === r.siteId);
        if (!s) return {};
        const host = s.domains.find((d) => d.primary)?.name ?? s.previewDomain;
        return leadsHere(s)
          ? { host, leadsHere: true, reached: true }
          : { host, addresses: ["198.51.100.7"] };
      },
      setSiteCache: (r) => change(r.siteId, { cacheSeconds: r.seconds }),
      emptySiteCache: () => ({}),
      setSiteLock: (r) =>
        change(r.siteId, {
          locked: r.locked,
          picture: r.locked ? SitePicture.DOOR : SitePicture.PAGE,
        }),
      explainSite: (r) =>
        down.has(r.siteId)
          ? {
              problem: "it answered 500 (Internal Server Error)",
              since: ago(41 * minute),
              says: 'PHP Parse error: syntax error, unexpected token "}" in sites/website/public/wp-content/themes/bean/functions.php on line 41',
              file: "sites/website/public/wp-content/themes/bean/functions.php",
              line: 41,
            }
          : {},
    }),
    made(CatalogService, {
      listCatalogApps: () => ({
        apps: [
          {
            id: "wordpress",
            name: "WordPress",
            summary: "For websites, blogs and shops.",
            website: "https://wordpress.org/",
            licence: "GPL-2.0-or-later",
            revision: 1,
            diskBytes: 200n * MB,
            wordpress: {
              languages: [
                { code: "en_GB", name: "English (UK)" },
                { code: "de_DE", name: "Deutsch" },
              ],
            },
          },
          {
            id: "laravel",
            name: "Laravel",
            summary: "A new app with PHP.",
            website: "https://laravel.com/",
            licence: "MIT",
            revision: 1,
            diskBytes: 150n * MB,
            laravel: {},
          },
          {
            id: "ghost",
            name: "Ghost",
            summary: "Writing, with newsletters.",
            website: "https://ghost.org/",
            licence: "MIT",
            revision: 2,
            memoryBytes: 512n * MB,
            diskBytes: GB,
          },
          {
            id: "umami",
            name: "Umami",
            summary: "Counts visitors without cookies.",
            website: "https://umami.is/",
            licence: "MIT",
            revision: 3,
            memoryBytes: 512n * MB,
            diskBytes: GB,
          },
        ],
        freeDiskBytes: 15n * GB,
      }),
      installCatalogApp: (r) => ({
        site: add(
          r.projectId,
          r.name,
          r.domain,
          r.catalogAppId === "wordpress"
            ? r.wordpress?.shop
              ? "WordPress with WooCommerce"
              : "WordPress"
            : r.catalogAppId === "laravel"
              ? "Laravel"
              : "The app",
        ),
      }),
    }),
    made(WordPressService, {
      readWordPressTry: (r) => ({
        last: tryOf(r.siteId),
        care: {
          ...(care.get(r.siteId) ?? { atNight: false, pages: [] }),
          closesEverywhere: closing.everywhere,
        },
        waits: turns.has(r.siteId),
      }),
      tryWordPressUpdates: (r) => {
        const wanted = [...(r.core ? [""] : []), ...r.plugins, ...r.themes];
        tries.set(r.siteId, { looked: 0, at: ago(0), wanted });
        return {};
      },
      stopWordPressTry: (r) => {
        tries.delete(r.siteId);
        return {};
      },
      setWordPressCare: (r) => {
        if (r.care) care.set(r.siteId, r.care);
        return {};
      },
      turnOffWordPressPlugins: (r) => {
        for (const p of r.plugins) off.add(`${r.siteId} ${p}`);
        return {};
      },
      getKnownHoles: () => ({ madeAt: ago(2 * hour), closesEverywhere: closing.everywhere }),
      setClosingHoles: (r) => {
        closing.everywhere = r.closesEverywhere;
        return {};
      },
      updateWordPresses: (r) => {
        for (const id of r.siteIds) turns.add(id);
        return {};
      },
      listWordPresses: (r) => {
        const words = r.search.toLowerCase();
        const list = allSites()
          .filter((s) => s.wordpress && !s.copy && mine().some((c) => c.project === s.projectId))
          .flatMap((s) => {
            const { old, forms, core } = partsOfSite(s.id);
            const project = s.projectId;
            const parts = [
              {
                ...{
                  kind: WordPressTriedKind.PLUGIN,
                  name: "contact-form-7",
                  title: "Contact Form 7",
                },
                ...{ version: forms ? "6.5" : "6.4", newVersion: forms ? "" : "6.5" },
                holes: forms ? undefined : known.forms,
              },
              ...(old
                ? [
                    {
                      ...{
                        kind: WordPressTriedKind.PLUGIN,
                        name: "woocommerce",
                        title: "WooCommerce",
                      },
                      ...{ version: "11.1", newVersion: "11.2", holes: known.shop },
                    },
                  ]
                : []),
            ];
            const named = [s.name, project, ...parts.map((p) => `${p.title} ${p.name}`)];
            if (!named.some((n) => n.toLowerCase().includes(words))) return [];
            return {
              ...{ siteId: s.id, site: s.name, projectId: s.projectId, project, readAt: night() },
              version: core ? "7.0.1" : "7.0",
              updates: parts.filter((p) => p.newVersion).length + (core ? 0 : 1),
              grade: old ? (forms ? Grade.SOON : Grade.NOW) : Grade.UNSPECIFIED,
              waits: turns.has(s.id),
              canChange: true,
              parts: parts.filter(
                (p) => p.holes || (words && p.title.toLowerCase().includes(words)),
              ),
            };
          })
          .sort((a, b) => b.grade - a.grade || b.updates - a.updates);
        return { sites: list, total: list.length, holesKnownAt: ago(2 * hour) };
      },
      readWordPress: (r) => {
        const old = !r.siteId.endsWith("journal");
        // What was tried on a copy and was good is there.
        const wanted = tries.get(r.siteId)?.wanted ?? [];
        const made = old && wanted.includes("");
        const forms = old && !wanted.includes("contact-form-7");
        const copy = allSites().find((s) => s.id === r.siteId)?.copy;
        return {
          wordpress: {
            held: copy && {
              paymentsInTest: ["Stripe"],
              paymentsHeld: ["Blumenpay"],
              mails: 2,
            },
            version: old && !made ? "7.0" : "7.0.1",
            newVersion: old && !made ? "7.0.1" : "",
            home: `/home/annas-tulips/sites/${old ? "shop" : "journal"}/public`,
            plugins: [
              ...(old
                ? [
                    {
                      name: "woocommerce",
                      title: "WooCommerce",
                      version: "11.1",
                      newVersion: "11.2",
                      active: true,
                      holes: known.shop,
                    },
                    {
                      name: "slides",
                      title: "Slide Show",
                      version: "3.1",
                      active: !off.has(`${r.siteId} slides`),
                      holes: known.slides,
                    },
                  ]
                : []),
              {
                name: "contact-form-7",
                title: "Contact Form 7",
                version: forms ? "6.4" : "6.5",
                newVersion: forms ? "6.5" : "",
                active: true,
                holes: forms ? known.forms : undefined,
              },
            ],
            themes: [{ name: "petal", title: "Petal", version: "2.3", active: true }],
            administrators: [{ login: "anna", displayName: "Anna Berg" }],
            holesKnownAt: ago(2 * hour),
          },
        };
      },
      copyWordPress: (r) => {
        const of = allSites().find((s) => s.id === r.siteId);
        return { site: of && addCopy(of) };
      },
      listHeldMails: (r) => ({ mails: mailOf(liveOf(r.siteId)).map((m) => ({ ...m, text: "" })) }),
      readHeldMail: (r) => ({ mail: mailOf(liveOf(r.siteId)).find((m) => m.id === r.mailId) }),
      compareWordPressCopy: (r) => ({
        changes: changed.filter((c) => !gone.has(`${r.siteId} ${c.id}`)),
        since: { orders: 3, comments: 12 },
      }),
      bringWordPressCopy: (r) => {
        brought.set(liveOf(r.siteId).id, { looked: 0, at: ago(0) });
        for (const id of r.changeIds) gone.add(`${r.siteId} ${id}`);
        return {};
      },
      readWordPressJob: (r) => {
        const job = brought.get(r.siteId);
        if (!job) return {};
        job.looked++;
        const runs = job.looked < 4;
        return {
          copyMadeAt: job.at,
          job: {
            kind: WordPressJobKind.BRING,
            state: runs ? WordPressJobState.RUNNING : WordPressJobState.SUCCEEDED,
            startedAt: job.at,
            endedAt: runs ? undefined : ago(0),
            lines: [
              "Looking what was changed in the copy.",
              "Making a copy of the site and its database.",
              "Success: Switched to 'Meadow' theme.",
            ].slice(0, job.looked),
          },
        };
      },
      signInToWordPress: () => ({
        url: "https://annas-tulips.example/wp-login.php",
        ticket: "made-up",
        expiresAt: ago(-minute),
      }),
    }),
    made(DatabaseService, {
      listDatabases: (r) => ({
        databases: [
          ...withDatabase(r.projectId).map((s) => ({
            id: `db-${s.id}`,
            projectId: r.projectId,
            engine: DatabaseEngine.MARIADB,
            name: `${s.name}`,
            host: "localhost",
            port: 3306,
            state: DatabaseState.READY,
            createdAt: s.createdAt,
          })),
          ...databases.filter((d) => d.projectId === r.projectId),
        ],
        users: usersOf(r.projectId),
      }),
      findDatabaseUses: (r) => ({
        uses: withDatabase(r.projectId).map((s) => ({ databaseId: `db-${s.id}`, siteIds: [s.id] })),
      }),
      createDatabase: (r) => {
        const postgres = r.engine === DatabaseEngine.POSTGRESQL;
        const project = customers.find((c) => c.project === r.projectId)?.id ?? "";
        const full = (name: string) => `${project}_${name}`;
        const database = {
          id: `db-${r.name}`,
          projectId: r.projectId,
          engine: r.engine,
          name: full(r.name),
          host: "127.0.0.1",
          port: postgres ? 5432 : 3306,
          state: DatabaseState.READY,
          createdAt: ago(0),
        };
        databases.push(database);
        return {
          database,
          ...(r.userName && {
            user: { id: `u-${r.userName}`, projectId: r.projectId, name: full(r.userName) },
            password: "v7Qm2LxT9rKe4HsWb8NcZ3pY",
          }),
        };
      },
      readDatabaseSizes: (r) => ({
        sizes: withDatabase(r.projectId).map((s, i) => ({
          databaseId: `db-${s.id}`,
          bytes: BigInt([310, 22, 48, 17, 64][i % 5] ?? 20) * MB,
        })),
      }),
    }),
    made(MailService, {
      listMail: (r) => ({
        domains: [
          {
            id: "d-annas-tulips",
            projectId: r.projectId,
            name: "annas-tulips.example",
            state: MailState.READY,
            use: MailUse.USED,
            lookedAt: ago(20 * minute),
            createdAt: ago(1000 * day),
          },
        ],
        mailboxes: mailboxes.map((m) => ({
          ...m,
          countedAt: ago(5 * minute),
          passwords: phones(m.id),
          createdAt: ago(900 * day),
        })),
        addresses: [
          {
            id: "f1",
            domainId: "d-annas-tulips",
            address: "info@annas-tulips.example",
            to: ["hello@annas-tulips.example"],
          },
        ],
        server: "mail.nordlicht.example",
        usualSizeBytes: 5n * GB,
        serverState: MailState.READY,
        looksForSpam: true,
        webmail: true,
        mayOpen: true,
      }),
      createMailbox: (r) => {
        mailboxes.push({
          id: `m-${r.name}`,
          domainId: "d-annas-tulips",
          address: `${r.name}@annas-tulips.example`,
          sizeBytes: 5n * GB,
          usedBytes: 0n,
          messages: 0,
        });
        return {
          mailbox: mailboxes.at(-1),
          password: r.password ? "" : "kwm4t-8rzh2-vn9qp-d6xre",
        };
      },
      listMailRecords: () => ({
        records: [
          [MailRecordPurpose.MX, "annas-tulips.example", "MX", "10 mail.nordlicht.example."],
          [
            MailRecordPurpose.SPF,
            "annas-tulips.example",
            "TXT",
            "v=spf1 a:mail.nordlicht.example include:servers.mcsv.net -all",
          ],
          [
            MailRecordPurpose.DKIM,
            "ik1._domainkey.annas-tulips.example",
            "TXT",
            "v=DKIM1; k=rsa; p=MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8A",
          ],
          [
            MailRecordPurpose.DMARC,
            "_dmarc.annas-tulips.example",
            "TXT",
            "v=DMARC1; p=quarantine; rua=mailto:dmarc@nordlicht.example",
          ],
          [
            MailRecordPurpose.SETTINGS,
            "autoconfig.annas-tulips.example",
            "CNAME",
            "mail.nordlicht.example.",
          ],
          [
            MailRecordPurpose.WEBMAIL,
            "webmail.annas-tulips.example",
            "CNAME",
            "mail.nordlicht.example.",
          ],
        ].map(([purpose, name, type, data]) => ({
          purpose: purpose as MailRecordPurpose,
          name: `${name}`,
          type: `${type}`,
          data: `${data}`,
          state: MailRecordState.THERE,
          byItself: true,
        })),
      }),
      getMailReports: () => ({
        since: ago(30 * day),
        until: ago(day),
        reporters: ["google.com", "yahoo.com", "outlook.com"],
        sources: [
          {
            address: "203.0.113.10",
            name: "mail.nordlicht.example",
            own: true,
            messages: 1240n,
            passed: 1240n,
          },
          { address: "198.51.100.77", name: "mail77.mcsv.net", messages: 860n, passed: 860n },
          { address: "192.0.2.200", messages: 12n, refused: 9n },
        ],
        connections: 912n,
        advice: FakesAdvice.READY,
        record: "v=DMARC1; p=quarantine; rua=mailto:dmarc@nordlicht.example",
        reportsHere: true,
      }),
      listMessages: (r) => ({
        messages: (
          [
            [22, false, "marie@weber-floristik.example", "hello", MessageState.ARRIVED, ""],
            [
              71,
              true,
              "orders",
              "ines@bikes-of-westend.example",
              MessageState.ARRIVED,
              "250 2.0.0 OK",
            ],
            [
              190,
              true,
              "orders",
              "ole@old-harbour.example",
              MessageState.WAITING,
              "451 4.7.1 Greylisted, please try again later",
            ],
          ] as const
        )
          .map(([at, out, from, to, state, said], i) => ({
            id: `q${i}`,
            at: ago(at * minute),
            out,
            from: from.includes("@") ? from : `${from}@annas-tulips.example`,
            to: to.includes("@") ? to : `${to}@annas-tulips.example`,
            state,
            said,
          }))
          .filter((m) => `${m.from} ${m.to}`.includes(r.search)),
      }),
    }),
    ...domains(),
    ...ways(),
    made(BackupService, {
      listBackups: (r) => ({
        // Whoever came today has none yet.
        backups: kept
          .filter((back) => back < ageOf(r.accountId))
          .map((i) => ({
            id: backupOf(r.accountId, i),
            kind: BackupKind.NIGHTLY,
            state: BackupState.SUCCEEDED,
            createdAt: night(i),
            startedAt: night(i),
            endedAt: night(i),
            files: 41_200n - BigInt(i * 31),
            bytes: 4200n * MB,
            addedBytes: BigInt(18 + ((i * 7) % 23)) * MB,
          })),
        restores: restores.filter((x) => x.project === r.accountId).map((x) => x.restore),
        nightly: true,
        nextAt: night(-1),
        keep: { days: 7, weeks: 4, months: 6 },
        // The host's own business, so its customers do not see where that is.
        place: { name: visitor() === "jonas" ? "backups at s3.nordlicht.example" : "" },
        storedBytes: 5100n * MB,
      }),
      listBackupFiles: (r) => ({
        files: listed(r.path).map((e) => ({
          name: e.name,
          type: e.type === FileType.DIRECTORY ? BackupFileType.FOLDER : BackupFileType.FILE,
          size: e.size,
          modifiedAt: ago(60 * day),
        })),
      }),
      listBackupDatabases: (r) => ({
        databases: withDatabase(projectOf(r.backupId)).map((s) => ({
          engine: "mariadb",
          name: s.name,
          bytes: 310n * MB,
          exists: true,
        })),
      }),
      listBackupMailboxes: () => ({
        mailboxes: mailboxes.map((m) => ({
          address: m.address,
          messages: BigInt(m.messages),
          bytes: m.usedBytes,
          exists: true,
          folders: [
            { name: "INBOX", messages: BigInt(m.messages - 40), bytes: m.usedBytes - 4n * MB },
            { name: "Sent", messages: 40n, bytes: 4n * MB },
          ],
        })),
      }),
      listBackupContainerApps: () => ({ apps: [] }),
      restoreBackup: (r) => {
        const project = projectOf(r.backupId);
        const restore = create(RestoreSchema, {
          id: `r${restores.length}`,
          backupAt: night(Number.parseInt(r.backupId.slice(1), 10)),
          inPlace: r.inPlace,
          items: r.items,
          state: RestoreState.RUNNING,
          createdAt: ago(0),
        });
        restores.push({ project, restore });
        // It is there after some seconds, and what was broken since works again.
        setTimeout(() => {
          restore.state = RestoreState.SUCCEEDED;
          restore.endedAt = create(TimestampSchema, ago(0));
          for (const { item } of r.items) {
            const site = item.case === "file" && /^sites\/([^/]+)/.exec(item.value)?.[1];
            const was = sites.get(project)?.find((s) => s.name === site);
            if (was && r.inPlace && down.delete(was.id)) was.picture = SitePicture.PAGE;
          }
        }, 4000);
        return { restore };
      },
      createBackupDownload: () => ({ url: "#download" }),
    }),
    made(FileService, {
      ...filesHere,
      readFile: (r, c) =>
        isEmpty(r.path)
          ? {
              content: new TextEncoder().encode(
                "<h1>New</h1><p>This site is ready. Upload its files to its folder.</p>",
              ),
            }
          : (filesHere.readFile?.(r, c) ?? {}),
      startUpload: (r) => ({ uploadId: String(r.size) }),
      sendUploadChunk: (r) => ({ done: Number(r.offset) + r.data.length >= Number(r.uploadId) }),
      unpackIntoSite: (r) => {
        unpacked.set(r.siteId, 0);
        return {};
      },
      readUnpacking: (r) => {
        const n = unpacked.get(r.siteId);
        if (n === undefined) return {};
        unpacked.set(r.siteId, n + 1);
        if (n < 2) {
          return {
            unpacking: { state: UnpackingState.RUNNING, files: 40 * n, allFiles: 128 },
          };
        }
        empty.delete(r.siteId);
        unpackedInto(allSites().find((s) => s.id === r.siteId)?.name ?? "");
        return {
          unpacking: {
            state: UnpackingState.DONE,
            files: 128,
            allFiles: 128,
            firstPage: "index.html",
            beside: ["package.json", "src"],
          },
        };
      },
      listFiles: (r) => ({
        path: r.path,
        home: "/home/annas-tulips",
        entries: isEmpty(r.path)
          ? [{ name: "index.html", type: FileType.FILE, size: 320n, mode: 0o644 }]
          : listed(r.path),
      }),
    }),
    made(MonitorService, {
      listAlerts: (r) => ({
        alerts: alerts
          .filter((a) => !a.siteId || down.has(a.siteId))
          .filter((a) =>
            visitor() === "jonas" && !r.accountId ? true : a.accountId === r.accountId,
          ),
      }),
      listSiteTraffic: (r) => ({
        sites: allSites()
          .filter((s) => s.projectId === r.accountId)
          .map((s, i) => ({
            siteId: s.id,
            name: s.name,
            requests: BigInt(Math.max(4312 - i * 3100, 90 + i)),
            failed: BigInt(i * 2),
            typicalTime: durationFromMs(Math.max(410 - i * 120, 60)),
            watched: true,
            health: s.locked
              ? undefined
              : {
                  checkedAt: ago(minute),
                  took: durationFromMs(400),
                  problem: down.has(s.id) ? "it answered 500 (Internal Server Error)" : "",
                },
            fromCache: BigInt(Math.max(3020 - i * 2200, 0)),
          })),
      }),
      getSiteTraffic: () => ({
        window: window_(24, hour),
        points: Array.from({ length: 24 }, (_, i) => ({
          at: ago((24 - i) * hour),
          answered: Math.max(0.2, wave(i, 3, 2)),
          redirected: 0.2,
          refused: 0.1,
          failed: 0,
          sent: 42_000n,
          typicalTime: durationFromMs(410),
          slowTime: durationFromMs(1200),
          fromCache: Math.max(0.1, wave(i, 2, 1.4)),
        })),
      }),
      listPageViews: (r) => ({
        sites: (sites.get(r.accountId) ?? []).map((s, i) => ({
          siteId: s.id,
          days: s.locked ? Array(14).fill(0n) : viewsIn(i, 14, 1).map(BigInt),
        })),
      }),
      getPageViews: (r) => {
        const all = allSites();
        const i = sitesOf(all.find((s) => s.id === r.siteId)?.projectId ?? "").sites.findIndex(
          (s) => s.id === r.siteId,
        );
        const [n, days] =
          r.span === PageViewSpan.MONTHS
            ? [12, 30]
            : r.span === PageViewSpan.WEEKS
              ? [13, 7]
              : [14, 1];
        const steps = viewsIn(i, n, days).map((views, back) => ({
          from: firstDay(n - 1 - back, days),
          // It is a quarter past nine: of today, not much is over.
          views: BigInt(back === n - 1 ? Math.round(views * 0.31) : views),
        }));
        return {
          steps,
          total: steps.reduce((sum, s) => sum + s.views, 0n),
          more: 212n,
          countedSince: firstDay(800, 1),
        };
      },
      getProjectMetrics: () => ({
        window: window_(60, minute),
        points: Array.from({ length: 60 }, (_, i) => ({
          at: ago((60 - i) * minute),
          cpus: Math.max(0.01, wave(i, 0.3, 0.25)),
          memoryBytes: BigInt(Math.round(wave(i, 620, 90))) * MB,
          processes: 14,
          diskRead: 20_000n,
          diskWritten: 34_000n,
          diskUsed: 4200n * MB,
        })),
      }),
    }),
  ];
}

/** What whoever looks around has added. */
/** The sites of a project that have a database: all but those of plain files. */
const withDatabase = (projectId: string) =>
  (sites.get(projectId) ?? []).filter((s) => s.kind !== SiteKind.STATIC);

/** Who gets into the databases: each site for itself, and one who only reads. */
const usersOf = (projectId: string) => {
  const own = withDatabase(projectId).map((s) => ({
    id: `db-${s.id}`,
    name: s.name,
  }));
  const user = (name: string, of: typeof own, preset: DatabasePreset) => ({
    id: `u-${projectId}-${name}`,
    projectId,
    name,
    engine: DatabaseEngine.MARIADB,
    state: DatabaseState.READY,
    grants: of.map((d) => ({ databaseId: d.id, databaseName: d.name, preset })),
  });
  return [
    ...own.slice(0, 2).map((d) => user(d.name, [d], DatabasePreset.ALL)),
    ...(own.length > 1 ? [user("reports", own.slice(0, 2), DatabasePreset.READ_ONLY)] : []),
  ];
};

const databases: {
  id: string;
  projectId: string;
  engine: DatabaseEngine;
  name: string;
  host: string;
  port: number;
  state: DatabaseState;
  createdAt: ReturnType<typeof ago>;
}[] = [];
