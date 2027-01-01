// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AccountSchema,
  AccountState,
  CatalogService,
  ChangeService,
  type ContainerAppSchema,
  ContainerAppService,
  type CreateSiteRequest,
  DnsRecordSchema,
  DomainBesideOthersSchema,
  DomainProofSchema,
  DomainSchema,
  FileService,
  InstallationState,
  type InstallCatalogAppRequest,
  LimitKind,
  type LookAtNameResponseSchema,
  MonitorService,
  Period,
  PlanService,
  ProcessKind,
  ProcessService,
  ProcessState,
  ProductKind,
  type Site,
  SiteInstallationSchema,
  SiteKind,
  SiteSchema,
  SiteService,
  SiteState,
  SubscriptionService,
  UnpackingState,
  WordPressService,
  ZoneService,
} from "@innkeeper/api";
import { useLocation } from "@tanstack/react-router";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi, signedIn } from "../../test-utils.tsx";
import { SitePage } from "../first/SitePage.tsx";
import { AddSite } from "./AddSite.tsx";

const mib = 1n << 20n;
const project = create(AccountSchema, {
  id: "a1",
  name: "tina",
  customerId: "c1",
  state: AccountState.READY,
  limits: { memoryBytes: 4096n * mib },
});

const catalogue = [
  {
    id: "wordpress",
    name: "WordPress",
    memoryBytes: 150n * mib,
    diskBytes: 150n * mib,
    wordpress: {
      languages: [
        { code: "de_DE", name: "Deutsch" },
        { code: "en_US", name: "English" },
        { code: "fr_FR", name: "Français" },
      ],
    },
  },
  {
    id: "ghost",
    name: "Ghost",
    summary: "A blog and newsletter.",
    website: "https://ghost.org",
    memoryBytes: 700n * mib,
    diskBytes: 1800n * mib,
  },
  {
    id: "laravel",
    name: "Laravel",
    summary: "A new app.",
    website: "https://laravel.com",
    memoryBytes: 150n * mib,
    diskBytes: 100n * mib,
    laravel: {
      queueWorkerCommand: "php artisan queue:work",
      schedulerCommand: "php artisan schedule:run",
    },
  },
];

const until = (year: number) => timestampFromDate(new Date(Date.UTC(year, 11, 31)));
const versions = [
  { version: "8.4", isDefault: true, securitySupported: true, securitySupportUntil: until(2028) },
  { version: "8.3", securitySupported: true, securitySupportUntil: until(2027) },
  { version: "7.4", securitySupportUntil: until(2022) },
];

const domainOf = (name: string) => create(DomainSchema, { name, primary: true });

/** A server that makes a site as far as the test says. */
function server({
  staff = false,
  zones = ["tina.example"],
  sites = [] as Site[],
  most = 5n as bigint | undefined,
  freeDiskBytes = 9000n * mib,
  look = {} as MessageInitShape<typeof LookAtNameResponseSchema>,
  refuse = undefined as (() => ConnectError) | undefined,
  preview = "",
} = {}) {
  const is = {
    sites,
    installs: [] as InstallCatalogAppRequest[],
    creates: [] as CreateSiteRequest[],
    asked: 0,
    ask: { leadsHere: true, reached: true, addresses: [] as string[] },
    unpacking: undefined as object | undefined,
    unpacked: [] as string[],
    sent: [] as string[],
    entries: [{ name: "index.html", size: 300n }] as object[],
    content: "<p>This site is ready. Upload its files to its folder.</p>",
    app: undefined as MessageInitShape<typeof ContainerAppSchema> | undefined,
    containers: [] as MessageInitShape<typeof ContainerAppSchema>[],
    processes: [] as object[],
    removed: [] as string[],
    changed: [] as string[],
    most,
  };
  const add = (name: string, domain: string, more: MessageInitShape<typeof SiteSchema>) => {
    const site = create(SiteSchema, {
      id: `s-${name}`,
      projectId: "a1",
      name,
      kind: SiteKind.PHP,
      state: SiteState.WAITING,
      previewDomain: preview,
      domains: domain ? [domainOf(domain)] : [],
      ...more,
    });
    is.sites = [...is.sites, site];
    return { site };
  };
  const change = (id: string, more: Partial<Site>) => {
    is.sites = is.sites.map((s) => (s.id === id ? { ...s, ...more } : s));
    return {};
  };
  const transport = createRouterTransport(({ service }) => {
    signedIn(service, {
      user: { id: "u1", name: "Tina Rose", email: "tina.rose@example.com" },
      ...(staff
        ? { role: "owner", permissions: ["projects.manage"] }
        : { customers: [{ customerId: "c1", name: "Tina", role: "owner" }] }),
    });
    service(CatalogService, {
      listCatalogApps: () => ({ apps: catalogue, freeDiskBytes }),
      installCatalogApp: (r) => {
        is.installs.push(r);
        if (refuse) throw refuse();
        const inside = r.catalogAppId === "ghost";
        return add(r.name, r.domain, {
          locked: true,
          kind: inside ? SiteKind.APP : SiteKind.PHP,
          wordpress: r.catalogAppId === "wordpress",
          appContainer: inside ? { appId: "app1", service: "web", containerPort: 80 } : undefined,
          installation: inside
            ? undefined
            : { appName: r.catalogAppId === "laravel" ? "Laravel" : "WordPress" },
        });
      },
      retryInstallation: (r) => {
        change(r.siteId, { installation: undefined, locked: false });
        return {};
      },
    });
    service(ZoneService, {
      listZones: () => ({ zones: zones.map((name) => ({ id: name, name })) }),
    });
    service(ContainerAppService, {
      listContainerApps: () => ({ apps: is.app ? [is.app, ...is.containers] : is.containers }),
    });
    service(ProcessService, { listProcesses: () => ({ processes: is.processes }) });
    service(MonitorService, {
      listPageViews: () => ({
        sites: [
          { siteId: "s-shop", days: Array(14).fill(100n) },
          { siteId: "s-old", days: Array(14).fill(0n) },
        ],
      }),
    });
    service(WordPressService, {
      readWordPress: () => ({
        wordpress: { version: "7.2", administrators: [{ login: "tina", displayName: "Tina" }] },
      }),
      signInToWordPress: () => ({ url: "https://x.example/.innkeeper/login", ticket: "T" }),
    });
    service(PlanService, {
      readProjectLimits: () => ({
        limits: {
          planName: "Medium",
          limits: [
            { kind: LimitKind.SITES, most: is.most, used: BigInt(is.sites.length) },
            { kind: LimitKind.MAILBOXES, most: 10n },
          ],
        },
      }),
    });
    service(SubscriptionService, {
      listSubscriptions: () => ({
        subscriptions: [
          {
            id: "sub1",
            productName: "Medium",
            kind: ProductKind.HOSTING,
            projectId: "a1",
            price: { id: "p1", period: Period.MONTH },
            pays: { gross: { units: 995n, currency: "EUR", digits: 2 } },
          },
        ],
      }),
    });
    service(ChangeService, {
      listChoices: () => ({
        choices: [
          // One that has not more of what is needed.
          {
            productName: "More mail",
            price: { id: "p2", period: Period.MONTH },
            limits: [{ kind: LimitKind.SITES, most: 2n }],
          },
          {
            productName: "Large",
            price: { id: "p3", period: Period.MONTH },
            pays: { units: 1990n, currency: "EUR", digits: 2 },
            atOnce: true,
            bill: { units: 231n, currency: "EUR", digits: 2 },
            limits: [
              { kind: LimitKind.SITES, most: 25n },
              { kind: LimitKind.MAILBOXES, most: 100n },
            ],
          },
        ],
      }),
      changeSubscription: (r) => {
        is.changed.push(r.priceId);
        is.most = 25n;
        return {};
      },
    });
    service(SiteService, {
      listPhpVersions: () => ({ versions }),
      listSites: () => ({ sites: is.sites }),
      createSite: (r) => {
        is.creates.push(r);
        if (refuse && !r.besideOthers) throw refuse();
        return add(r.name, r.domain, { kind: r.kind });
      },
      lookAtName: (r) => ({ domain: r.domain, leadsHere: true, ...look }),
      askSite: () => {
        is.asked++;
        return { host: is.sites.at(-1)?.domains[0]?.name ?? preview, ...is.ask };
      },
      setSiteLock: (r) => change(r.siteId, { locked: r.locked }),
      removeSite: (r) => {
        is.removed.push(r.id);
        is.sites = is.sites.filter((s) => s.id !== r.id);
        return {};
      },
    });
    service(FileService, {
      listFiles: () => ({ entries: is.entries }),
      readFile: () => ({ content: new TextEncoder().encode(is.content) }),
      startUpload: (r) => {
        is.sent.push(r.path);
        return { uploadId: String(r.size), done: r.size === 0n };
      },
      sendUploadChunk: (r) => ({ done: Number(r.offset) + r.data.length >= Number(r.uploadId) }),
      unpackIntoSite: (r) => {
        is.unpacked.push(r.path);
        return {};
      },
      readUnpacking: () => ({ unpacking: is.unpacking }),
    });
  });
  return { is, change, transport };
}

/** The panel, as far as it matters here: the page, and then that of the site. */
function Panel() {
  const [, , , section, item] = useLocation({ select: (l) => l.pathname })
    .slice(1)
    .split("/");
  return section === "sites" && item ? (
    <SitePage projectId="a1" name={item} canManage />
  ) : (
    <AddSite project={project} canManage wish={item} />
  );
}

const open = (transport: ReturnType<typeof server>["transport"], item = "") =>
  renderWithApi(<Panel />, transport, `/panel/projects/a1/new-site${item && `/${item}`}`);

const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
const press = (name: string | RegExp) => fireEvent.click(screen.getByRole("button", { name }));
const more = () => press(/^More/);
const steps = () =>
  within(screen.getByRole("list", { name: /^How far/ }))
    .getAllByRole("listitem")
    .map((s) => s.textContent);

afterEach(() => vi.restoreAllMocks());

describe("Add a site", () => {
  it("puts a WordPress online with two questions, and works out the rest", async () => {
    const { is, change, transport } = server();
    const { container } = open(transport);
    expect(await screen.findByRole("radio", { name: "WordPress" })).toBeChecked();
    expect(await screen.findByText("tina.example is free.")).toBeVisible();
    type("Its name, before your domain", "Spring fair");
    expect(await screen.findByText("spring-fair.tina.example is free.")).toBeVisible();
    expect(screen.getByRole("button", { name: /^More/ })).toHaveTextContent(
      "It is called “Spring Fair”, in English. You sign in as tina.rose, without a password.",
    );
    expect(screen.getByRole("region", { name: "What you get" })).toHaveTextContent(
      "Part of your plan. You use 0 of 5 sites.",
    );
    await expectAccessible(container);
    press("Put it online");
    expect(await screen.findByRole("heading", { name: "Spring Fair is being made" })).toBeVisible();
    expect(is.installs[0]).toMatchObject({
      projectId: "a1",
      catalogAppId: "wordpress",
      name: "spring-fair",
      domain: "spring-fair.tina.example",
      addWww: false,
      wordpress: {
        title: "Spring Fair",
        language: "en_US",
        adminUser: "tina.rose",
        adminEmail: "tina.rose@example.com",
        shop: false,
      },
    });
    // Nothing has its check before the server says so.
    expect(steps()[0]).toBe("Now: A place of its ownsites/spring-fair");
    expect(is.asked).toBe(0);
    await expectAccessible(container);

    change("s-spring-fair", { state: SiteState.READY, locked: false, installation: undefined });
    expect(
      await screen.findByRole("heading", { name: "Spring Fair is up" }, { timeout: 8_000 }),
    ).toBeVisible();
    expect(screen.getByRole("img", { name: "A door, and its light is on" })).toBeVisible();
    expect(screen.getByRole("link", { name: "Look at it" })).toHaveAttribute(
      "href",
      "https://spring-fair.tina.example/",
    );
    await expectAccessible(container);
    const tab = { opener: window, location: { href: "" }, close: vi.fn() };
    vi.spyOn(window, "open").mockReturnValue(tab as unknown as Window);
    press("Write the first page");
    await waitFor(() => expect(tab.location.href).toBe("https://x.example/.innkeeper/login#T"));
  }, 15_000);

  it("opens a shop, with what somebody changed under More", async () => {
    const { is, transport } = server();
    const { container } = open(transport, "shop");
    expect(await screen.findByRole("radio", { name: "A shop" })).toBeChecked();
    more();
    type("Title", " Tina's roses ");
    type("Language", "fr_FR");
    type("Your name in it", "tina");
    type("It writes to", "shop@tina.example");
    type("Site name", "Bad Name");
    await expectAccessible(container);
    await screen.findByText("tina.example is free.");
    press("Put it online");
    expect(await screen.findByRole("alert")).toHaveTextContent("Use 3 to 32 lowercase letters");
    expect(is.installs).toHaveLength(0);
    type("Site name", "roses");
    fireEvent.click(screen.getByRole("checkbox", { name: "Also www.tina.example" }));
    press("Put it online");
    await screen.findByRole("heading", { name: "Tina is being made" });
    expect(is.installs[0]).toMatchObject({
      name: "roses",
      domain: "tina.example",
      addWww: false,
      wordpress: {
        title: "Tina's roses",
        language: "fr_FR",
        adminUser: "tina",
        adminEmail: "shop@tina.example",
        shop: true,
      },
    });
  });

  it("says what is wrong with a name, and keeps what somebody typed", async () => {
    const shop = create(SiteSchema, {
      id: "s-shop",
      name: "shop",
      domains: [domainOf("tina.example")],
    });
    const { is, transport } = server({
      sites: [shop],
      look: { site: "shop", problem: "tina.example is that of your site shop" },
    });
    open(transport);
    expect(
      await screen.findByText("tina.example itself has your shop already. Give this one a name."),
    ).toBeVisible();
    press("Put it online");
    expect(await screen.findByRole("alert")).toHaveTextContent("Give this one a name.");
    expect(is.installs).toHaveLength(0);
  });

  it("keeps the answers if the server refuses", async () => {
    const { is, transport } = server({
      refuse: () => new ConnectError("the domain is taken", Code.AlreadyExists),
    });
    open(transport, "ghost");
    await screen.findByText("tina.example is free.");
    type("Its name, before your domain", "blog");
    await screen.findByText("blog.tina.example is free.");
    press("Put it online");
    expect(await screen.findByRole("alert")).toHaveTextContent(/domain is taken/i);
    expect(screen.getByLabelText("Its name, before your domain")).toHaveValue("blog");
    expect(screen.getByRole("radio", { name: "Ghost" })).toBeChecked();
    expect(is.installs).toHaveLength(1);
  });

  it("tells whose domain it is only by how to show it, and lets staff add one all the same", async () => {
    const proof = server({
      refuse: () =>
        new ConnectError("x", Code.FailedPrecondition, undefined, [
          {
            desc: DomainProofSchema,
            value: {
              domain: "tina.example",
              recordName: "_innkeeper.tina.example",
              recordValue: "w0rd",
            },
          },
        ]),
    });
    const { unmount } = open(proof.transport);
    await screen.findByText("tina.example is free.");
    press("Put it online");
    expect(await screen.findByText("Somebody else has entered tina.example here")).toBeVisible();
    expect(screen.getByLabelText("Value of the TXT record")).toHaveValue("w0rd");
    unmount();

    const beside = server({
      staff: true,
      refuse: () =>
        new ConnectError("somebody else has one beside it", Code.FailedPrecondition, undefined, [
          { desc: DomainBesideOthersSchema, value: { domain: "tina.example", project: "bert" } },
        ]),
    });
    open(beside.transport, "files");
    await screen.findByText("tina.example is free.");
    press("Make its place");
    fireEvent.click(await screen.findByRole("button", { name: "Add tina.example all the same" }));
    await screen.findByRole("heading", { name: /is being made$/ });
    expect(beside.is.creates.map((c) => c.besideOthers)).toEqual([false, true]);
  });

  it("makes a place for files, with PHP or without, and warns about old versions", async () => {
    const { is, transport } = server();
    const { container } = open(transport, "files");
    await screen.findByText("tina.example is free.");
    more();
    const php = await screen.findByLabelText("PHP version");
    await waitFor(() => expect(php).toHaveValue("8.4"));
    expect(screen.getByRole("button", { name: /^More/ })).toHaveTextContent(
      "PHP 8.4, for plain pages too. Its files are in sites/tina.",
    );
    expect(screen.getByRole("option", { name: "7.4, no security fixes" })).toBeInTheDocument();
    fireEvent.change(php, { target: { value: "7.4" } });
    expect(screen.getByText(/fixed no security problems in PHP 7.4 since/)).toBeVisible();
    fireEvent.change(php, { target: { value: "" } });
    expect(screen.getByLabelText("Folder")).toHaveAttribute("placeholder", "sites/tina/public");
    type("Folder", "public_html");
    await expectAccessible(container);
    press("Make its place");
    await waitFor(() =>
      expect(is.creates[0]).toMatchObject({
        name: "tina",
        domain: "tina.example",
        addWww: true,
        kind: SiteKind.STATIC,
        phpVersion: "",
        folder: "public_html",
      }),
    );
  });

  it("takes a ZIP file or a folder, and says what became of it", async () => {
    const { is, change, transport } = server();
    const { container } = open(transport, "files");
    await screen.findByText("tina.example is free.");
    press("Make its place");
    await screen.findByRole("heading", { name: "Tina is being made" });
    change("s-tina", { state: SiteState.READY });
    expect(
      await screen.findByRole("heading", { name: "Now your files" }, { timeout: 8_000 }),
    ).toBeVisible();
    await expectAccessible(container);
    expect(screen.queryByText("What people do next")).toBeNull();

    // One that is no ZIP file.
    is.unpacking = { state: UnpackingState.FAILED, problem: "This is no ZIP file." };
    fireEvent.change(screen.getByLabelText("A ZIP file with your site"), {
      target: { files: [new File(["x"], "site.zip")] },
    });
    expect(await screen.findByText("This is no ZIP file.")).toBeVisible();
    expect(is.sent[0]).toMatch(/^\.innkeeper-upload-[0-9a-f]{16}\.zip$/);
    expect(is.unpacked).toEqual(is.sent);

    // A folder comes as one, without what nobody means to bring.
    const page = new File(["<h1>Hi</h1>"], "index.html");
    Object.defineProperty(page, "webkitRelativePath", { value: "site/index.html" });
    const junk = new File(["x"], ".DS_Store");
    Object.defineProperty(junk, "webkitRelativePath", { value: "site/.DS_Store" });
    is.unpacking = {
      state: UnpackingState.DONE,
      files: 1,
      allFiles: 1,
      firstPage: "index.html",
      beside: ["src"],
      leftOut: ["../x"],
      leftOutCount: 1,
    };
    is.entries = [{ name: "index.html", size: 11n }];
    is.content = "<h1>Hi</h1>";
    fireEvent.change(screen.getByLabelText("A folder with your site"), {
      target: { files: [page, junk] },
    });
    expect(
      await screen.findByRole("heading", { name: "Tina is up" }, { timeout: 8_000 }),
    ).toBeVisible();
    expect(screen.getByText("1 file is there. Visitors get index.html first.")).toBeVisible();
    expect(screen.getByText(/^Visitors do not get to src/)).toBeVisible();
    expect(screen.getByText("Left out: ../x.")).toBeVisible();
    await expectAccessible(container);
  }, 25_000);

  it("has an app of the project answer: a web app, or the web server of a container app", async () => {
    const { is, transport } = server();
    const first = open(transport);
    await screen.findByText("tina.example is free.");
    expect(screen.queryByRole("radio", { name: "An app that runs here" })).toBeNull();
    first.unmount();

    is.processes = [
      { id: "p1", name: "api", kind: ProcessKind.WEB, port: 20000 },
      { id: "p2", name: "next", kind: ProcessKind.WEB, port: 20001 },
      { id: "p3", name: "queue", kind: ProcessKind.WORKER },
    ];
    is.containers = [
      {
        id: "k1",
        name: "press",
        services: [
          { name: "db", ports: [{ containerPort: 3306, port: 20010 }] },
          { name: "web", ports: [{ containerPort: 80, port: 20011 }] },
        ],
      },
    ];
    const second = open(transport);
    fireEvent.click(await screen.findByRole("radio", { name: "An app that runs here" }));
    const select = screen.getByLabelText("Which one answers");
    // The web server first, though the database comes before it by name.
    expect(
      within(within(select).getByRole("group", { name: "Container apps" })).getAllByRole(
        "option",
      )[0],
    ).toHaveTextContent("press: web (port 80)");
    fireEvent.change(select, { target: { value: "web p2" } });
    await screen.findByText("tina.example is free.");
    press("Put it online");
    await waitFor(() =>
      expect(is.creates[0]).toMatchObject({ kind: SiteKind.APP, appProcessId: "p2", folder: "" }),
    );
    second.unmount();
    is.processes = [];
    is.sites = [];
    open(transport);
    fireEvent.click(await screen.findByRole("radio", { name: "An app that runs here" }));
    await screen.findByText("tina.example is free.");
    press("Put it online");
    await waitFor(() =>
      expect(is.creates[1]).toMatchObject({
        kind: SiteKind.APP,
        appProcessId: "",
        appContainer: { appId: "k1", service: "web", containerPort: 80 },
      }),
    );
  });

  it("installs an app that wants its first account made, closed until then", async () => {
    const { is, change, transport } = server({
      zones: [],
      preview: "ghost-tina.203-0-113-10.sslip.io",
      freeDiskBytes: 500n * mib,
    });
    const { container } = open(transport, "ghost");
    expect(await screen.findByRole("radio", { name: "Ghost" })).toBeChecked();
    expect(screen.getByText(/About 700 MiB of memory and 1.8 GiB of disk space/)).toBeVisible();
    expect(screen.getByText(/has 500 MiB of free disk space/)).toBeVisible();
    press("Decide later");
    expect(screen.getByText(/^It gets an address from us for now/)).toBeVisible();
    is.app = {
      id: "app1",
      name: "ghost",
      state: ProcessState.APPLYING,
      catalog: { appId: "ghost", name: "Ghost", setupText: "Make your account there." },
    };
    press("Put it online");
    await screen.findByRole("heading", { name: "Ghost is being made" });
    expect(is.installs[0]).toMatchObject({ name: "ghost", domain: "", addWww: false });
    expect(is.installs[0]?.wordpress).toBeUndefined();
    change("s-ghost", { state: SiteState.READY });
    is.app = { ...is.app, state: ProcessState.READY };
    expect(
      await screen.findByRole("heading", { name: "Ghost is ready for you" }, { timeout: 8_000 }),
    ).toBeVisible();
    expect(screen.getByText(/^Make your account there\. Then open it to everyone/)).toBeVisible();
    expect(
      screen.getByRole("button", { name: "Open it, and make your account: ghost" }),
    ).toBeEnabled();
    await expectAccessible(container);
    press("Open to everyone: ghost");
    expect(await screen.findByRole("heading", { name: "Ghost is up" })).toBeVisible();
    expect(screen.queryByRole("button", { name: /^Open/ })).toBeNull();
  }, 15_000);

  it("offers an address to what has none", async () => {
    const { is, change, transport } = server({ zones: [] });
    open(transport, "ghost");
    await screen.findByRole("radio", { name: "Ghost" });
    press("Decide later");
    is.app = { id: "app1", name: "ghost", state: ProcessState.READY };
    press("Put it online");
    await screen.findByRole("heading", { name: "Ghost is being made" });
    change("s-ghost", { state: SiteState.READY });
    expect(
      await screen.findByRole("link", { name: "Give it an address" }, { timeout: 8_000 }),
    ).toHaveAttribute("href", "/panel/projects/a1/sites/ghost/address");
    expect(screen.queryByRole("button", { name: /^Open/ })).toBeNull();
    expect(is.asked).toBe(0);
  }, 15_000);

  it("offers Laravel's worker and scheduler", async () => {
    const { is, transport } = server();
    open(transport, "laravel");
    await screen.findByText("tina.example is free.");
    more();
    expect(screen.getByRole("checkbox", { name: "A queue worker" })).toBeChecked();
    expect(screen.getByText(/php artisan queue:work/)).toBeVisible();
    fireEvent.click(screen.getByRole("checkbox", { name: "The scheduler, every minute" }));
    press("Put it online");
    await waitFor(() =>
      expect(is.installs[0]).toMatchObject({
        catalogAppId: "laravel",
        laravel: { queueWorker: true, scheduler: false },
      }),
    );
  });

  it("says what to change for a domain elsewhere, and goes on by itself", async () => {
    const { is, change, transport } = server({
      zones: [],
      look: { leadsHere: false, addresses: ["198.51.100.7"] },
      preview: "fair-tina.203-0-113-10.sslip.io",
    });
    is.ask = { leadsHere: false, reached: false, addresses: ["198.51.100.7"] };
    const { container } = open(transport);
    await screen.findByRole("radio", { name: "WordPress" });
    type("Your domain", "https://Tulip-Fair.example/");
    expect(await screen.findByText(/^It leads to another place today/)).toBeVisible();
    press("Put it online");
    await screen.findByRole("heading", { name: "Tulip Fair is being made" });
    expect(is.installs[0]).toMatchObject({ domain: "tulip-fair.example", addWww: true });
    change("s-tulip-fair", {
      state: SiteState.READY,
      locked: false,
      installation: undefined,
      dnsRecords: ["tulip-fair.example", "www.tulip-fair.example"].map((name) =>
        create(DnsRecordSchema, { name, type: "A", value: "203.0.113.10" }),
      ),
    });
    const box = await screen.findByRole("region", { name: "Needs you" }, { timeout: 8_000 });
    expect(box).toHaveTextContent("Let tulip-fair.example lead here");
    expect(within(box).getAllByRole("listitem")).toHaveLength(2);
    expect(within(box).getByRole("status")).toHaveTextContent("it still led to 198.51.100.7");
    expect(
      decodeURIComponent(
        within(box)
          .getByRole("link", { name: /^Send this/ })
          .getAttribute("href") ?? "",
      ),
    ).toContain("A  www.tulip-fair.example  203.0.113.10");
    expect(screen.getByRole("heading", { name: "Tulip Fair is ready" })).toBeVisible();
    expect(steps()[1]).toMatch(/Waits for you: Its address/);
    expect(screen.getByRole("link", { name: "fair-tina.203-0-113-10.sslip.io" })).toBeVisible();
    await expectAccessible(container);
    is.ask = { leadsHere: true, reached: true, addresses: [] };
    press("Look now");
    expect(await screen.findByRole("heading", { name: "Tulip Fair is up" })).toBeVisible();
    expect(screen.queryByRole("region", { name: "Needs you" })).toBeNull();
  }, 15_000);

  it("leads to the records of a domain whose DNS is here, if they lead elsewhere", async () => {
    const at = (more: object) =>
      create(SiteSchema, {
        id: "s-blog",
        projectId: "a1",
        name: "blog",
        kind: SiteKind.PHP,
        state: SiteState.READY,
        domains: [
          create(DomainSchema, {
            name: "tina.example",
            primary: true,
            zone: "tina.example",
            ...more,
          }),
        ],
      });
    for (const [more, link, says] of [
      [{ zoneUsed: true }, "To its records", /has a record of its own/],
      [{ zoneRecords: true }, "How that goes", /our name servers have to be entered/],
    ] as const) {
      const { is, transport } = server({ sites: [at(more)] });
      is.ask = { leadsHere: false, reached: false, addresses: ["198.51.100.7"] };
      const { unmount, container } = renderWithApi(
        <Panel />,
        transport,
        "/panel/projects/a1/sites/blog",
      );
      const box = await screen.findByRole("region", { name: "Needs you" });
      expect(box).toHaveTextContent(says);
      expect(within(box).getByRole("link", { name: link })).toHaveAttribute(
        "href",
        "/panel/projects/a1/domains/tina.example",
      );
      await expectAccessible(container);
      unmount();
    }
  });

  it("leads whoever has a site elsewhere to the page that brings it", async () => {
    const { transport } = server();
    open(transport);
    fireEvent.click(await screen.findByRole("radio", { name: "I have a site elsewhere" }));
    expect(screen.getByRole("link", { name: "Bring it here" })).toHaveAttribute(
      "href",
      "/panel/projects/a1/bring",
    );
    expect(screen.queryByRole("button", { name: "Put it online" })).toBeNull();
  });
});

describe("a plan that is full", () => {
  const sites = ["shop", "old"].map((name) =>
    create(SiteSchema, { id: `s-${name}`, projectId: "a1", name, state: SiteState.READY }),
  );

  it("says so before anybody types, and shows the next one with its price", async () => {
    const { is, transport } = server({ sites, most: 2n });
    const { container } = open(transport);
    expect(
      await screen.findByText("Your plan has room for two sites, and both are there."),
    ).toBeVisible();
    expect(screen.queryByRole("form")).toBeNull();
    const next = await screen.findByRole("region", { name: "What comes next" });
    expect(next).toHaveTextContent(/Large.*19\.90.*Sites25/);
    expect(next).toHaveTextContent("The bill is €2.31");
    // Those first that nobody opens.
    expect(
      within(screen.getByRole("list", { name: "Sites that can go" }))
        .getAllByRole("listitem")
        .map((l) => l.textContent),
    ).toEqual([
      expect.stringMatching(/^old.*0 page views in 14 days/),
      expect.stringMatching(/^shop.*1,400 page views/),
    ]);
    await expectAccessible(container);
    press("Change to Large");
    expect(await screen.findByRole("form", { name: "New site" })).toBeVisible();
    expect(is.changed).toEqual(["p3"]);
  });

  it("makes room by removing a site", async () => {
    const { is, transport } = server({ sites, most: 2n });
    open(transport);
    fireEvent.click(await screen.findByRole("button", { name: "Remove old…" }));
    const dialog = await screen.findByRole("dialog", { name: "Remove old?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove it" }));
    expect(await screen.findByRole("form", { name: "New site" })).toBeVisible();
    expect(is.removed).toEqual(["s-old"]);
  });

  it("leads the staff to the project's plan", async () => {
    const { transport } = server({ sites, most: 2n, staff: true });
    open(transport);
    expect(
      await screen.findByText("The project's plan has room for two sites, and both are there."),
    ).toBeVisible();
    expect(screen.getByRole("link", { name: "To its plan" })).toHaveAttribute(
      "href",
      "/console/accounts",
    );
  });
});

describe("a site that could not be made", () => {
  it("says why, tries again, and can be removed", async () => {
    const site = create(SiteSchema, {
      id: "s-blog",
      projectId: "a1",
      name: "blog",
      kind: SiteKind.PHP,
      state: SiteState.READY,
      locked: true,
      wordpress: true,
      domains: [domainOf("blog.tina.example")],
      installation: create(SiteInstallationSchema, {
        appName: "WordPress",
        state: InstallationState.FAILED,
        message: "it stopped (exit-code)\nError: no network",
      }),
    });
    const { transport } = server({ sites: [site] });
    const { container } = renderWithApi(<Panel />, transport, "/panel/projects/a1/sites/blog");
    expect(await screen.findByRole("heading", { name: "Blog could not be made" })).toBeVisible();
    expect(screen.getByText(/^WordPress could not be installed\. It stopped/)).toBeVisible();
    expect(screen.getByText("Error: no network")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Remove the site…" })).toBeEnabled();
    await expectAccessible(container);
    press("Try again: blog");
    // Nobody made it just now, so what follows is its usual page.
    expect(await screen.findByRole("heading", { level: 1, name: "blog" })).toBeVisible();
  });

  it("is nobody's to add who may only look", async () => {
    const { transport } = server();
    renderWithApi(<AddSite project={project} canManage={false} />, transport);
    expect(await screen.findByText(/^Only somebody who manages the project/)).toBeVisible();
    expect(screen.queryByRole("form")).toBeNull();
  });
});
