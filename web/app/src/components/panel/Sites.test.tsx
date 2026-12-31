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
  DomainCheckSchema,
  DomainSchema,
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

  it("creates an App site, and offers apps only when the project has one", async () => {
    const create = vi.fn();
    const { unmount } = renderWithApi(<Sites projectId="a1" canManage />, api({ create }, [], []));
    const empty = await screen.findByRole("form", { name: "New site" });
    expect(within(empty).queryByRole("radio", { name: "An app" })).not.toBeInTheDocument();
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

  it("sends a site to a container app's service", async () => {
    const create = vi.fn();
    renderWithApi(<Sites projectId="a1" canManage />, api({ create }, [blog], [], containers));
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
  });

  it("says how each site is, and leads to its page", async () => {
    const list = vi.fn();
    renderWithApi(<Sites projectId="a1" canManage={false} />, api({ list }, [blog, php]));
    const all = await screen.findByRole("list", { name: "Sites" });
    expect(within(all).getByRole("link", { name: "blog" })).toHaveAttribute(
      "href",
      "/panel/projects/a1/sites/blog",
    );
    expect(within(all).getByRole("link", { name: "example.com" })).toHaveAttribute(
      "href",
      "https://example.com/",
    );
    expect(within(all).getAllByText("Ready")).toHaveLength(2);
    expect(list).toHaveBeenCalledWith(expect.objectContaining({ projectId: "a1" }));
    expect(screen.queryByRole("form", { name: "New site" })).toBeNull();
    await expectAccessible();
  });
});
