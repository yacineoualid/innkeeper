// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  AddDomainResponseSchema,
  CheckDomainsResponseSchema,
  type CreateSiteRequest,
  CreateSiteResponseSchema,
  DnsRecordSchema,
  DomainCheckSchema,
  DomainSchema,
  ListSitesResponseSchema,
  RemoveSiteResponseSchema,
  SiteSchema,
  SiteService,
  SiteState,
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
});
