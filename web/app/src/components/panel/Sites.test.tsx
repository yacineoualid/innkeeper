// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AddDomainResponseSchema,
  AddPathRouteResponseSchema,
  CheckDomainsResponseSchema,
  ContainerAppSchema,
  ContainerAppService,
  type CreateSiteRequest,
  CreateSiteResponseSchema,
  DnsRecordSchema,
  DomainBesideOthersSchema,
  DomainCheckSchema,
  DomainProofSchema,
  DomainSchema,
  InstallationState,
  ListPhpVersionsResponseSchema,
  ListProcessesResponseSchema,
  ListSitesResponseSchema,
  PathRouteSchema,
  PhpSettingsSchema,
  PhpVersionSchema,
  ProcessKind,
  ProcessSchema,
  ProcessService,
  type ReadSiteLogRequest,
  ReadSiteLogResponseSchema,
  type RemovedSiteSchema,
  RemovePathRouteResponseSchema,
  RemoveSiteResponseSchema,
  SiteInstallationSchema,
  SiteKind,
  SiteLog,
  SiteSchema,
  SiteService,
  SiteState,
  UpdateSiteResponseSchema,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { Sites } from "./Sites.tsx";

const day = timestampFromDate(new Date("2026-12-25T10:00:00Z"));

const blog = create(SiteSchema, {
  id: "s1",
  name: "blog",
  projectId: "a1",
  projectName: "alice",
  documentRoot: "/home/alice/sites/blog/public",
  state: SiteState.READY,
  previewDomain: "blog-alice.203-0-113-10.sslip.io",
  domains: [
    create(DomainSchema, {
      name: "example.com",
      primary: true,
      certificateNotAfter: timestampFromDate(new Date("2027-03-01T00:00:00Z")),
      certificateIssuer: "R11",
    }),
    create(DomainSchema, { name: "www.example.com", redirectTo: "example.com" }),
  ],
  dnsRecords: [
    create(DnsRecordSchema, { name: "example.com", type: "A", value: "203.0.113.10" }),
    create(DnsRecordSchema, { name: "www.example.com", type: "A", value: "203.0.113.10" }),
  ],
});

const php = create(SiteSchema, {
  id: "s3",
  name: "shop",
  projectId: "a1",
  projectName: "alice",
  documentRoot: "/home/alice/sites/shop/public",
  state: SiteState.READY,
  kind: SiteKind.PHP,
  phpVersion: "8.3",
  phpSettings: create(PhpSettingsSchema, {
    memoryLimitMib: 256,
    uploadMaxMib: 64,
    maxExecutionSeconds: 60,
  }),
});

const until = (year: number) => timestampFromDate(new Date(Date.UTC(year, 11, 31)));
const versions = [
  create(PhpVersionSchema, {
    version: "8.4",
    isDefault: true,
    securitySupported: true,
    securitySupportUntil: until(2028),
  }),
  create(PhpVersionSchema, {
    version: "8.3",
    securitySupported: true,
    securitySupportUntil: until(2027),
  }),
  create(PhpVersionSchema, {
    version: "7.4",
    securitySupportUntil: timestampFromDate(new Date(Date.UTC(2022, 10, 28))),
  }),
];

const apps = [
  create(ProcessSchema, { id: "p1", name: "api", kind: ProcessKind.WEB, port: 20000 }),
  create(ProcessSchema, { id: "p2", name: "next", kind: ProcessKind.WEB, port: 20001 }),
  create(ProcessSchema, { id: "p3", name: "queue", kind: ProcessKind.WORKER }),
];

const shop = create(SiteSchema, {
  id: "s4",
  name: "store",
  projectId: "a1",
  projectName: "alice",
  documentRoot: "/home/alice/sites/store/public",
  state: SiteState.READY,
  kind: SiteKind.APP,
  appProcessId: "p2",
  appName: "next",
  pathRoutes: [create(PathRouteSchema, { prefix: "/api", processId: "p1", processName: "api" })],
});

const containers = [
  create(ContainerAppSchema, {
    id: "c1",
    name: "press",
    services: [
      { name: "db", ports: [{ containerPort: 3306, port: 20010 }] },
      { name: "web", ports: [{ containerPort: 80, port: 20011 }] },
    ],
  }),
];

function api(
  calls: Record<string, (req: unknown) => void>,
  sites = [blog],
  processes = apps,
  containerApps: typeof containers = [],
  removed: MessageInitShape<typeof RemovedSiteSchema>[] = [],
) {
  return createRouterTransport(({ service }) => {
    service(ContainerAppService, { listContainerApps: () => ({ apps: containerApps }) });
    service(ProcessService, {
      listProcesses: () => create(ListProcessesResponseSchema, { processes }),
    });
    service(SiteService, {
      listSites: (req) => {
        calls.list?.(req);
        return create(ListSitesResponseSchema, { sites, removed });
      },
      putSiteBack: (req) => {
        calls.back?.(req);
        return {
          site: blog,
          leftOut: ["example.net did not come back: another site has it now."],
        };
      },
      createSite: (req: CreateSiteRequest) => {
        calls.create?.(req);
        return create(CreateSiteResponseSchema, {
          site: create(SiteSchema, { id: "s2", name: req.name }),
        });
      },
      addDomain: (req) => {
        calls.add?.(req);
        return create(AddDomainResponseSchema, { site: blog });
      },
      addPathRoute: (req) => {
        calls.addRoute?.(req);
        return create(AddPathRouteResponseSchema, { site: shop });
      },
      removePathRoute: (req) => {
        calls.removeRoute?.(req);
        return create(RemovePathRouteResponseSchema, { site: shop });
      },
      checkDomains: () =>
        create(CheckDomainsResponseSchema, {
          checks: [
            create(DomainCheckSchema, { name: "example.com", pointsHere: true }),
            create(DomainCheckSchema, {
              name: "www.example.com",
              addresses: ["198.51.100.7"],
            }),
          ],
        }),
      removeSite: (req) => {
        calls.remove?.(req);
        return create(RemoveSiteResponseSchema, {});
      },
      updateSite: (req) => {
        calls.update?.(req);
        return create(UpdateSiteResponseSchema, { site: php });
      },
      setSiteLock: (req) => {
        calls.lock?.(req);
        return { site: blog };
      },
      setSiteCache: (req) => {
        calls.cache?.(req);
        return { site: php };
      },
      emptySiteCache: (req) => {
        calls.emptyCache?.(req);
        return {};
      },
      openLockedSite: (req) => {
        calls.open?.(req);
        return {
          url: `https://${req.domain || "example.com"}/.innkeeper/open`,
          key: "K".repeat(43),
          path: "/",
        };
      },
      listPhpVersions: () => create(ListPhpVersionsResponseSchema, { versions }),
      readSiteLog: (req: ReadSiteLogRequest) => {
        calls.log?.(req);
        if (calls.logFails)
          throw new ConnectError(
            "the site's server is not connected; try again once it is online",
            Code.FailedPrecondition,
          );
        const lines =
          req.log === SiteLog.ACCESS
            ? [
                '203.0.113.7 - - [19/Dec/2026:10:00:00 +0000] "GET /cart.php HTTP/1.1" 200 512',
                '203.0.113.8 - - [19/Dec/2026:10:00:01 +0000] "GET /<img src=x onerror=alert(1)> HTTP/1.1" 404 0',
              ]
            : [];
        return create(ReadSiteLogResponseSchema, {
          lines,
          sizeBytes: BigInt(lines.join("\n").length),
          readAt: timestampFromDate(new Date("2026-12-19T10:00:05Z")),
        });
      },
    });
  });
}

describe("Sites", () => {
  it("puts a removed site back, and says what did not come with it", async () => {
    const back = vi.fn();
    const removed = [
      { id: "old", name: "old", domains: ["example.net", "www.example.net"], removedAt: day },
      { id: "bare", name: "bare", removedAt: day },
    ];
    renderWithApi(<Sites projectId="p1" canManage />, api({ back }, [blog], apps, [], removed));
    const list = await screen.findByRole("list", { name: "Removed in the last 30 days" });
    const items = within(list).getAllByRole("listitem");
    expect(items[0]).toHaveTextContent(/^old · example\.net, www\.example\.net, removed on /);
    expect(items[1]).toHaveTextContent(/^bare · no domain, removed on /);
    fireEvent.click(screen.getByRole("button", { name: "Put old back" }));
    expect(
      await screen.findByText(/not all of it. example.net did not come back: another site/),
    ).toBeInTheDocument();
    expect(back).toHaveBeenCalledWith(expect.objectContaining({ siteId: "old" }));
    await expectAccessible();
  });

  it("lets staff add a domain beside somebody else's, once they know", async () => {
    const add = vi.fn((req: { besideOthers: boolean }) => {
      if (req.besideOthers) return;
      throw new ConnectError(
        "login.example.com is below example.com, which somebody else has here",
        Code.FailedPrecondition,
        undefined,
        [
          {
            desc: DomainBesideOthersSchema,
            value: {
              domain: "login.example.com",
              other: "example.com",
              project: "bread",
              customer: "Annas Bakery",
            },
          },
        ],
      );
    });
    renderWithApi(<Sites projectId="a1" canManage />, api({ add: add as never }));
    fireEvent.change(await screen.findByLabelText("Add a domain to blog"), {
      target: { value: "login.example.com" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Add domain" }));
    expect(await screen.findByText(/is below example.com/)).toHaveTextContent(
      "It is in the project bread, of Annas Bakery.",
    );
    await expectAccessible();
    fireEvent.click(screen.getByRole("button", { name: "Add login.example.com all the same" }));
    await waitFor(() => expect(add).toHaveBeenCalledTimes(2));
    expect(add.mock.calls[1]?.[0]).toMatchObject({ siteId: "s1", besideOthers: true });
  });

  it("says how to get a domain that somebody else has entered", async () => {
    const add = vi.fn(() => {
      throw new ConnectError(
        "somebody else has entered tulips.example here",
        Code.FailedPrecondition,
        undefined,
        [
          {
            desc: DomainProofSchema,
            value: {
              domain: "tulips.example",
              recordName: "_innkeeper.tulips.example",
              recordValue: "aword",
            },
          },
        ],
      );
    });
    renderWithApi(<Sites projectId="a1" canManage />, api({ add: add as never }));
    fireEvent.change(await screen.findByLabelText("Add a domain to blog"), {
      target: { value: "tulips.example" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Add domain" }));
    expect(await screen.findByText("Somebody else has entered tulips.example here")).toBeVisible();
    expect(screen.getByLabelText("Name of the TXT record")).toHaveValue(
      "_innkeeper.tulips.example",
    );
    expect(screen.getByLabelText("Value of the TXT record")).toHaveValue("aword");
    await expectAccessible();
  });

  it("shows a project's sites, their domains and the DNS records to add", async () => {
    const list = vi.fn();
    renderWithApi(<Sites projectId="a1" canManage={false} />, api({ list }));
    const sites = await screen.findByRole("list", { name: "Sites" });
    expect(within(sites).getByRole("heading", { name: "blog" })).toBeInTheDocument();
    expect(within(sites).getByText("Ready")).toBeInTheDocument();
    expect(
      within(sites).getByRole("link", { name: "blog-alice.203-0-113-10.sslip.io" }),
    ).toHaveAttribute("href", "https://blog-alice.203-0-113-10.sslip.io/");
    expect(within(sites).getByText(/^Certificate until .*, issued by R11$/)).toBeInTheDocument();
    expect(within(sites).getByText("No certificate yet")).toBeInTheDocument();
    expect(within(sites).getByText("/home/alice/sites/blog/public")).toBeInTheDocument();
    const domains = within(sites).getByRole("list", { name: "Domains of blog" });
    expect(within(domains).getByText("Primary")).toBeInTheDocument();
    expect(within(domains).getByText("redirects to example.com")).toBeInTheDocument();
    expect(within(sites).getAllByRole("cell", { name: "203.0.113.10" })).toHaveLength(2);
    expect(list).toHaveBeenCalledWith(expect.objectContaining({ projectId: "a1" }));
    expect(screen.queryByRole("button", { name: /Remove/ })).not.toBeInTheDocument();
    await expectAccessible();
  });

  it("says of a domain whether its DNS is here, and when all names below one work", async () => {
    const site = [
      create(SiteSchema, {
        ...blog,
        dnsRecords: [],
        domains: [
          create(DomainSchema, { name: "example.com", primary: true, zone: "example.com" }),
          create(DomainSchema, {
            name: "*.example.com",
            zone: "example.com",
            zoneRecords: true,
          }),
          create(DomainSchema, {
            name: "*.example.net",
            zone: "example.net",
            zoneRecords: true,
            zoneUsed: true,
          }),
        ],
      }),
    ];
    renderWithApi(<Sites projectId="a1" canManage />, api({}, site));
    const list = await screen.findByRole("list", { name: "Domains of blog" });
    const [own, below, used] = within(list).getAllByRole("listitem");
    expect(own).toHaveTextContent(
      "Its DNS is here: a record of example.com says where it leads. example.com does not lead here yet",
    );
    expect(below).toHaveTextContent("Its certificate comes once example.com leads here");
    expect(below).toHaveTextContent("Its DNS is here, in example.com");
    expect(used).toHaveTextContent("Its certificate is on its way");
    expect(screen.queryByText(/Add these records/)).not.toBeInTheDocument();
    // All names below have www. among them.
    fireEvent.change(screen.getByLabelText("Add a domain to blog"), {
      target: { value: "*.shop.example.com" },
    });
    expect(screen.getAllByLabelText("Also www.")[0]).toBeDisabled();
    await expectAccessible();
  });

  it("creates a site with its domain and www.", async () => {
    const create = vi.fn();
    renderWithApi(<Sites projectId="a1" canManage />, api({ create }, []));
    expect(await screen.findByText("No sites yet")).toBeInTheDocument();
    const form = screen.getByRole("form", { name: "New site" });
    fireEvent.change(within(form).getByLabelText("Site name"), { target: { value: "Bad Name" } });
    fireEvent.click(within(form).getByRole("button", { name: "Create site" }));
    expect(
      await within(form).findByText(
        "Use 3 to 32 lowercase letters, digits and hyphens, starting with a letter.",
      ),
    ).toBeInTheDocument();
    expect(create).not.toHaveBeenCalled();

    fireEvent.change(within(form).getByLabelText("Site name"), { target: { value: "shop" } });
    fireEvent.change(within(form).getByLabelText("Domain"), {
      target: { value: "shop.example.com" },
    });
    expect(within(form).getByLabelText("Folder")).toHaveAttribute(
      "placeholder",
      "sites/shop/public",
    );
    fireEvent.change(within(form).getByLabelText("Folder"), { target: { value: "public_html" } });
    fireEvent.click(within(form).getByRole("button", { name: "Create site" }));
    await waitFor(() =>
      expect(create).toHaveBeenCalledWith(
        expect.objectContaining({
          projectId: "a1",
          name: "shop",
          domain: "shop.example.com",
          folder: "public_html",
          addWww: true,
        }),
      ),
    );
    await expectAccessible();
  });

  it("checks where the domains point", async () => {
    renderWithApi(<Sites projectId="a1" canManage={false} />, api({}));
    fireEvent.click(await screen.findByRole("button", { name: "Check DNS" }));
    expect(await screen.findByText("Points here")).toBeInTheDocument();
    expect(screen.getByText("Not pointing here")).toBeInTheDocument();
    expect(screen.getByText("points at 198.51.100.7")).toBeInTheDocument();
  });

  it("adds a domain and removes a site", async () => {
    const add = vi.fn();
    const remove = vi.fn();
    renderWithApi(<Sites projectId="a1" canManage />, api({ add, remove }));
    const domain = await screen.findByLabelText("Add a domain to blog");
    fireEvent.change(domain, { target: { value: "example.org" } });
    fireEvent.click(screen.getByRole("button", { name: "Add domain" }));
    await waitFor(() =>
      expect(add).toHaveBeenCalledWith(
        expect.objectContaining({ siteId: "s1", domain: "example.org", addWww: true }),
      ),
    );
    fireEvent.click(screen.getByRole("button", { name: "Remove blog" }));
    await waitFor(() => expect(remove).toHaveBeenCalledWith(expect.objectContaining({ id: "s1" })));
  });

  it("creates a PHP site with the default version, and warns about old ones", async () => {
    const create = vi.fn();
    renderWithApi(<Sites projectId="a1" canManage />, api({ create }, []));
    const form = await screen.findByRole("form", { name: "New site" });
    expect(within(form).queryByLabelText("PHP version")).not.toBeInTheDocument();
    fireEvent.click(within(form).getByRole("radio", { name: "PHP" }));
    const select = await within(form).findByLabelText("PHP version");
    await waitFor(() => expect(select).toHaveValue("8.4"));
    expect(within(form).getByRole("option", { name: "8.4 (default)" })).toBeInTheDocument();
    expect(
      within(form).getByRole("option", { name: "7.4, no security fixes" }),
    ).toBeInTheDocument();

    fireEvent.change(select, { target: { value: "7.4" } });
    expect(
      within(form).getByText(/fixed no security problems in PHP 7.4 since/),
    ).toBeInTheDocument();
    fireEvent.change(select, { target: { value: "8.4" } });

    fireEvent.change(within(form).getByLabelText("Site name"), { target: { value: "shop" } });
    fireEvent.click(within(form).getByRole("button", { name: "Create site" }));
    await waitFor(() =>
      expect(create).toHaveBeenCalledWith(
        expect.objectContaining({ name: "shop", kind: SiteKind.PHP, phpVersion: "8.4" }),
      ),
    );
    await expectAccessible();
  });

  it("changes a PHP site's version and settings, checked first", async () => {
    const update = vi.fn();
    renderWithApi(<Sites projectId="a1" canManage />, api({ update }, [php]));
    const sites = await screen.findByRole("list", { name: "Sites" });
    expect(within(sites).getByText("PHP 8.3")).toBeInTheDocument();
    fireEvent.click(within(sites).getByRole("button", { name: "Change what shop runs" }));
    const form = screen.getByRole("form", { name: "What shop runs" });
    expect(within(form).getByLabelText("PHP version")).toHaveValue("8.3");

    fireEvent.change(within(form).getByLabelText("Memory limit (MiB)"), {
      target: { value: "8" },
    });
    fireEvent.click(within(form).getByRole("button", { name: "Save" }));
    expect(
      await within(form).findByText("Use a memory limit of 32 to 4096 MiB."),
    ).toBeInTheDocument();
    expect(update).not.toHaveBeenCalled();

    fireEvent.change(within(form).getByLabelText("Memory limit (MiB)"), {
      target: { value: "512" },
    });
    fireEvent.change(within(form).getByLabelText("PHP version"), { target: { value: "8.4" } });
    fireEvent.click(within(form).getByLabelText(/Show errors in pages/));
    fireEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(update).toHaveBeenCalledWith(
        expect.objectContaining({
          id: "s3",
          kind: SiteKind.PHP,
          phpVersion: "8.4",
          phpSettings: expect.objectContaining({
            memoryLimitMib: 512,
            uploadMaxMib: 64,
            maxExecutionSeconds: 60,
            displayErrors: true,
          }),
        }),
      ),
    );
    await waitFor(() =>
      expect(screen.queryByRole("form", { name: "What shop runs" })).not.toBeInTheDocument(),
    );
    await expectAccessible();
  });

  it("shows the end of a PHP site's logs, to readers too", async () => {
    const log = vi.fn();
    renderWithApi(<Sites projectId="a1" canManage={false} />, api({ log }, [php, blog]));
    const sites = await screen.findByRole("list", { name: "Sites" });
    expect(within(sites).queryByRole("button", { name: "Logs of blog" })).not.toBeInTheDocument();
    const button = within(sites).getByRole("button", { name: "Logs of shop" });
    expect(button).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(button);
    expect(button).toHaveAttribute("aria-expanded", "true");
    const logs = screen.getByRole("region", { name: "Logs of shop" });
    expect(await within(logs).findByText("No lines yet.")).toBeInTheDocument();
    expect(log).toHaveBeenLastCalledWith(
      expect.objectContaining({ siteId: "s3", log: SiteLog.ERROR, lines: 100 }),
    );

    fireEvent.click(within(logs).getByRole("radio", { name: "Requests" }));
    const access = await within(logs).findByRole("region", { name: "Access log of shop" });
    expect(access).toHaveTextContent("GET /cart.php");
    // A visitor's markup stays text.
    expect(access).toHaveTextContent("GET /<img src=x onerror=alert(1)>");
    expect(access.querySelector("img")).toBeNull();
    expect(
      within(logs).getByText(/^Every line, read .*\. Logs are kept 14 days\.$/),
    ).toBeInTheDocument();
    expect(log).toHaveBeenLastCalledWith(expect.objectContaining({ log: SiteLog.ACCESS }));
    await expectAccessible();

    const calls = log.mock.calls.length;
    fireEvent.click(within(logs).getByRole("button", { name: "Fetch again" }));
    await waitFor(() => expect(log).toHaveBeenCalledTimes(calls + 1));

    fireEvent.click(button);
    expect(screen.queryByRole("region", { name: "Logs of shop" })).not.toBeInTheDocument();
  });

  it("says when a site's logs cannot be read", async () => {
    renderWithApi(<Sites projectId="a1" canManage />, api({ logFails: () => {} }, [php]));
    fireEvent.click(await screen.findByRole("button", { name: "Logs of shop" }));
    const logs = screen.getByRole("region", { name: "Logs of shop" });
    expect(await within(logs).findByText(/server is not connected/)).toBeInTheDocument();
  });

  it("turns a PHP site static, keeping its PHP for later", async () => {
    const update = vi.fn();
    renderWithApi(<Sites projectId="a1" canManage />, api({ update }, [php]));
    fireEvent.click(await screen.findByRole("button", { name: "Change what shop runs" }));
    const form = screen.getByRole("form", { name: "What shop runs" });
    fireEvent.click(within(form).getByRole("radio", { name: "Static files" }));
    expect(within(form).getByText(/PHP files are neither run nor served/)).toBeInTheDocument();
    fireEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(update).toHaveBeenCalledWith(
        expect.objectContaining({ id: "s3", kind: SiteKind.STATIC }),
      ),
    );
  });

  it("shows an App site, with its app and its path routes", async () => {
    renderWithApi(<Sites projectId="a1" canManage={false} />, api({}, [shop]));
    const sites = await screen.findByRole("list", { name: "Sites" });
    expect(within(sites).getByText("App: next")).toBeInTheDocument();
    expect(within(sites).getByText(/Its requests go to the web app next/)).toBeInTheDocument();
    expect(within(sites).queryByText("/home/alice/sites/store/public")).not.toBeInTheDocument();
    const routes = within(sites).getByRole("list", { name: "Path routes of store" });
    expect(within(routes).getByText("/api")).toBeInTheDocument();
    expect(within(routes).getByText("goes to the web app api")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Remove the path route/ })).not.toBeInTheDocument();
    await expectAccessible();
  });

  it("adds a path route, checked first, and removes one", async () => {
    const addRoute = vi.fn();
    const removeRoute = vi.fn();
    renderWithApi(<Sites projectId="a1" canManage />, api({ addRoute, removeRoute }, [shop]));
    const path = await screen.findByLabelText("Send a path of store to an app");
    // Only web apps: a worker listens on no port.
    const app = screen.getByLabelText("App for the path of store");
    await waitFor(() => expect(within(app).getAllByRole("option")).toHaveLength(2));

    fireEvent.change(path, { target: { value: "/admin/" } });
    fireEvent.click(screen.getByRole("button", { name: "Add path route" }));
    expect(
      await screen.findByText(
        "A path starts with a slash and does not end with one, such as /api.",
      ),
    ).toBeInTheDocument();
    expect(path).toHaveAttribute("aria-invalid", "true");
    expect(addRoute).not.toHaveBeenCalled();

    fireEvent.change(path, { target: { value: "/admin" } });
    fireEvent.change(app, { target: { value: "web p2" } });
    fireEvent.click(screen.getByRole("button", { name: "Add path route" }));
    await waitFor(() =>
      expect(addRoute).toHaveBeenCalledWith(
        expect.objectContaining({ siteId: "s4", prefix: "/admin", processId: "p2" }),
      ),
    );
    fireEvent.click(screen.getByRole("button", { name: "Remove the path route /api" }));
    await waitFor(() =>
      expect(removeRoute).toHaveBeenCalledWith(
        expect.objectContaining({ siteId: "s4", prefix: "/api" }),
      ),
    );
  });

  it("creates an App site, and offers apps only when the project has one", async () => {
    const create = vi.fn();
    const { unmount } = renderWithApi(<Sites projectId="a1" canManage />, api({ create }, [], []));
    const empty = await screen.findByRole("form", { name: "New site" });
    expect(within(empty).queryByRole("radio", { name: "An app" })).not.toBeInTheDocument();
    expect(screen.queryByLabelText(/Send a path of/)).not.toBeInTheDocument();
    unmount();

    renderWithApi(<Sites projectId="a1" canManage />, api({ create }, []));
    const form = await screen.findByRole("form", { name: "New site" });
    fireEvent.click(await within(form).findByRole("radio", { name: "An app" }));
    fireEvent.change(within(form).getByLabelText("App"), { target: { value: "web p2" } });
    fireEvent.change(within(form).getByLabelText("Site name"), { target: { value: "store" } });
    fireEvent.click(within(form).getByRole("button", { name: "Create site" }));
    await waitFor(() =>
      expect(create).toHaveBeenCalledWith(
        expect.objectContaining({ name: "store", kind: SiteKind.APP, appProcessId: "p2" }),
      ),
    );
    await expectAccessible();
  });

  it("sends a site and its paths to a container app's service", async () => {
    const create = vi.fn();
    const addRoute = vi.fn();
    renderWithApi(
      <Sites projectId="a1" canManage />,
      api({ create, addRoute }, [blog], [], containers),
    );
    const form = await screen.findByRole("form", { name: "New site" });
    fireEvent.click(await within(form).findByRole("radio", { name: "An app" }));
    // The web server first, though the database comes before it by name.
    const select = within(form).getByLabelText("App");
    expect(within(select).getAllByRole("option")[0]).toHaveTextContent("press: web (port 80)");
    expect(within(select).getByRole("group", { name: "Container apps" })).toBeInTheDocument();
    expect(within(select).queryByRole("group", { name: "Web apps" })).not.toBeInTheDocument();
    fireEvent.change(within(form).getByLabelText("Site name"), { target: { value: "store" } });
    fireEvent.click(within(form).getByRole("button", { name: "Create site" }));
    const web = expect.objectContaining({ appId: "c1", service: "web", containerPort: 80 });
    await waitFor(() =>
      expect(create).toHaveBeenCalledWith(
        expect.objectContaining({ kind: SiteKind.APP, appProcessId: "", appContainer: web }),
      ),
    );

    fireEvent.change(screen.getByLabelText("Send a path of blog to an app"), {
      target: { value: "/shop" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Add path route" }));
    await waitFor(() =>
      expect(addRoute).toHaveBeenCalledWith(
        expect.objectContaining({ prefix: "/shop", processId: "", container: web }),
      ),
    );
    await expectAccessible();
  });

  it("shows a site that a container app serves, and keeps the app when saved", async () => {
    const update = vi.fn();
    const web = { appId: "c1", appName: "press", service: "web", containerPort: 80 };
    const store = create(SiteSchema, {
      id: "s5",
      name: "store",
      kind: SiteKind.APP,
      appName: "press",
      appContainer: web,
      pathRoutes: [{ prefix: "/data", container: { ...web, service: "db", containerPort: 3306 } }],
    });
    renderWithApi(<Sites projectId="a1" canManage />, api({ update }, [store], apps, containers));
    expect(await screen.findByText("App: press")).toBeInTheDocument();
    expect(
      screen.getByText(
        /Its requests go to the service web of the container app press, on port 80\./,
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText("goes to the service db of the container app press, on port 3306"),
    ).toBeInTheDocument();
    // The form starts with the site's own app, not with the first.
    await screen.findByLabelText("App for the path of store");
    fireEvent.click(screen.getByRole("button", { name: "Change what store runs" }));
    const form = screen.getByRole("form", { name: "What store runs" });
    expect(within(form).getByLabelText("App")).toHaveValue("container c1 web 80");
    fireEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(update).toHaveBeenCalledWith(
        expect.objectContaining({
          appProcessId: "",
          appContainer: expect.objectContaining({ appId: "c1", service: "web" }),
        }),
      ),
    );
  });

  it("shows an app on its way into a site, and offers nothing that would disturb it", async () => {
    const message = "Downloading WordPress.";
    const site = create(SiteSchema, {
      ...php,
      locked: true,
      previewDomain: "shop-alice.203-0-113-10.sslip.io",
      installation: create(SiteInstallationSchema, {
        appName: "WordPress",
        state: InstallationState.RUNNING,
        message,
      }),
    });
    const { container } = renderWithApi(<Sites projectId="a1" canManage />, api({}, [site]));
    expect(await screen.findByText("Installing WordPress")).toBeInTheDocument();
    expect(screen.getByText(/WordPress is being installed\. Downloading/)).toBeInTheDocument();
    expect(screen.queryByText("Closed to visitors")).toBeNull();
    expect(screen.queryByRole("button", { name: /^(Open|Close|Change|Try)/ })).toBeNull();
    expect(screen.getByRole("button", { name: "Remove shop" })).toBeEnabled();
    await expectAccessible(container);
  });

  it("turns a static site into an App site", async () => {
    const update = vi.fn();
    renderWithApi(<Sites projectId="a1" canManage />, api({ update }));
    fireEvent.click(await screen.findByRole("button", { name: "Change what blog runs" }));
    const form = screen.getByRole("form", { name: "What blog runs" });
    fireEvent.click(await within(form).findByRole("radio", { name: "An app" }));
    expect(within(form).getByText(/its files are no longer served/)).toBeInTheDocument();
    expect(within(form).getByLabelText("App")).toHaveValue("web p1");
    fireEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(update).toHaveBeenCalledWith(
        expect.objectContaining({ id: "s1", kind: SiteKind.APP, appProcessId: "p1" }),
      ),
    );
  });

  it("changes the folder of a site, and keeps it otherwise", async () => {
    const update = vi.fn();
    renderWithApi(<Sites projectId="a1" canManage />, api({ update }));
    fireEvent.click(await screen.findByRole("button", { name: "Change what blog runs" }));
    const form = screen.getByRole("form", { name: "What blog runs" });
    const folder = within(form).getByLabelText("Folder");
    expect(folder).toHaveValue("sites/blog/public");
    fireEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(update).toHaveBeenCalledTimes(1));
    expect(update.mock.calls[0]?.[0].folder).toBeUndefined();

    fireEvent.click(await screen.findByRole("button", { name: "Change what blog runs" }));
    const again = screen.getByRole("form", { name: "What blog runs" });
    fireEvent.change(within(again).getByLabelText("Folder"), { target: { value: "public_html" } });
    fireEvent.click(within(again).getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(update).toHaveBeenLastCalledWith(expect.objectContaining({ folder: "public_html" })),
    );
  });

  describe("closed to visitors", () => {
    const closed = create(SiteSchema, { ...blog, locked: true });
    const address = (host: string) =>
      `https://${host}/.innkeeper/open#key=${"K".repeat(43)}&to=%2F`;

    it("closes a site", async () => {
      const lock = vi.fn();
      renderWithApi(<Sites projectId="a1" canManage />, api({ lock }));
      expect(screen.queryByText("Closed to visitors")).toBeNull();
      fireEvent.click(await screen.findByRole("button", { name: "Close to visitors: blog" }));
      await waitFor(() =>
        expect(lock).toHaveBeenCalledWith(expect.objectContaining({ siteId: "s1", locked: true })),
      );
    });

    it("lets this browser in, on the site's domain or its preview", async () => {
      const open = vi.fn();
      const lock = vi.fn();
      const tab = { opener: {} as unknown, location: { href: "" }, close: vi.fn() };
      const newTab = vi.spyOn(window, "open").mockReturnValue(tab as unknown as Window);
      try {
        const { container } = renderWithApi(
          <Sites projectId="a1" canManage />,
          api({ open, lock }, [closed]),
        );
        fireEvent.click(await screen.findByRole("button", { name: "Open in this browser: blog" }));
        expect(screen.getByText("Closed to visitors")).toBeInTheDocument();
        await waitFor(() => expect(tab.location.href).toBe(address("example.com")));
        expect(tab.opener).toBeNull();
        expect(open).toHaveBeenCalledWith(expect.objectContaining({ siteId: "s1", domain: "" }));
        // A link to the preview would show this browser a closed site too.
        const preview = "blog-alice.203-0-113-10.sslip.io";
        expect(screen.queryByRole("link", { name: preview })).toBeNull();
        fireEvent.click(screen.getByRole("button", { name: `Open the preview: ${preview}` }));
        await waitFor(() => expect(tab.location.href).toBe(address(preview)));
        await expectAccessible(container);
        fireEvent.click(screen.getByRole("button", { name: "Open to everyone: blog" }));
        await waitFor(() =>
          expect(lock).toHaveBeenCalledWith(
            expect.objectContaining({ siteId: "s1", locked: false }),
          ),
        );
      } finally {
        newTab.mockRestore();
      }
    });

    it("offers a link when the browser blocks the tab", async () => {
      const newTab = vi.spyOn(window, "open").mockReturnValue(null);
      try {
        renderWithApi(<Sites projectId="a1" canManage />, api({}, [closed]));
        fireEvent.click(await screen.findByRole("button", { name: "Open in this browser: blog" }));
        const link = await screen.findByRole("link", { name: "Open blog" });
        expect(link).toHaveAttribute("href", address("example.com"));
        expect(link).toHaveAttribute("rel", "noopener noreferrer");
      } finally {
        newTab.mockRestore();
      }
    });

    it("waits until the server has the site as it is now", async () => {
      const applying = create(SiteSchema, { ...closed, state: SiteState.APPLYING });
      renderWithApi(<Sites projectId="a1" canManage />, api({}, [applying]));
      expect(
        await screen.findByRole("button", { name: "Open in this browser: blog" }),
      ).toBeDisabled();
    });

    it("tells those who may only look, without a way in", async () => {
      renderWithApi(<Sites projectId="a1" canManage={false} />, api({}, [closed]));
      expect(await screen.findByText("Closed to visitors")).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: /open|close/i })).toBeNull();
    });
  });

  describe("page cache", () => {
    const kept = create(SiteSchema, { ...php, cacheSeconds: 60 });

    it("is turned on for a time", async () => {
      const cache = vi.fn();
      const { container } = renderWithApi(
        <Sites projectId="a1" canManage />,
        api({ cache }, [php]),
      );
      const time = await screen.findByLabelText("Keep pages of shop for the next visitors");
      expect(time).toHaveValue("0");
      const save = screen.getByRole("button", { name: "Save the page cache of shop" });
      expect(save).toBeDisabled();
      expect(screen.queryByRole("button", { name: /empty the page cache/i })).toBeNull();
      fireEvent.change(time, { target: { value: "600" } });
      expect(screen.getByText(/see a change up to 10 minutes later/)).toBeInTheDocument();
      fireEvent.click(save);
      await waitFor(() =>
        expect(cache).toHaveBeenCalledWith(expect.objectContaining({ siteId: "s3", seconds: 600 })),
      );
      await expectAccessible(container);
    });

    it("is emptied, and says so", async () => {
      const emptyCache = vi.fn();
      renderWithApi(<Sites projectId="a1" canManage />, api({ emptyCache }, [kept]));
      expect(await screen.findByLabelText(/keep pages of shop/i)).toHaveValue("60");
      expect(screen.getByText(/see a change up to a minute later/)).toBeInTheDocument();
      fireEvent.click(screen.getByRole("button", { name: "Empty the page cache of shop" }));
      expect(await screen.findByText(/the cache is empty/i)).toBeInTheDocument();
      expect(emptyCache).toHaveBeenCalledWith(expect.objectContaining({ siteId: "s3" }));
    });

    it("shows a time that was set elsewhere", async () => {
      renderWithApi(
        <Sites projectId="a1" canManage />,
        api({}, [create(SiteSchema, { ...php, cacheSeconds: 30 })]),
      );
      expect(await screen.findByLabelText(/keep pages of shop/i)).toHaveValue("30");
    });

    it("is not there for a static site, and only said to those who may not change it", async () => {
      renderWithApi(<Sites projectId="a1" canManage={false} />, api({}, [blog, kept]));
      expect(await screen.findByText(/pages are kept .* for a minute/i)).toBeInTheDocument();
      expect(screen.queryByLabelText(/keep pages of/i)).toBeNull();
    });
  });
});
