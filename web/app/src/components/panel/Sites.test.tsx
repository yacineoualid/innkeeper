// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AddDomainResponseSchema,
  CheckDomainsResponseSchema,
  type CreateSiteRequest,
  CreateSiteResponseSchema,
  DnsRecordSchema,
  DomainCheckSchema,
  DomainSchema,
  ListPhpVersionsResponseSchema,
  ListSitesResponseSchema,
  PhpSettingsSchema,
  PhpVersionSchema,
  type ReadSiteLogRequest,
  ReadSiteLogResponseSchema,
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

function api(calls: Record<string, (req: unknown) => void>, sites = [blog]) {
  return createRouterTransport(({ service }) => {
    service(SiteService, {
      listSites: (req) => {
        calls.list?.(req);
        return create(ListSitesResponseSchema, { sites });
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
    fireEvent.click(within(form).getByRole("button", { name: "Create site" }));
    await waitFor(() =>
      expect(create).toHaveBeenCalledWith(
        expect.objectContaining({
          projectId: "a1",
          name: "shop",
          domain: "shop.example.com",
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
});
