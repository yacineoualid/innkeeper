// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  DomainSchema,
  ListSitesResponseSchema,
  type RemovedSiteSchema,
  SiteKind,
  SiteSchema,
  SiteService,
  SiteState,
} from "@innkeeper/api";
import { fireEvent, screen, within } from "@testing-library/react";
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
});

function api(
  calls: Record<string, (req: unknown) => void>,
  sites = [blog],
  removed: MessageInitShape<typeof RemovedSiteSchema>[] = [],
) {
  return createRouterTransport(({ service }) => {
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
    renderWithApi(<Sites projectId="p1" canManage />, api({ back }, [blog], removed));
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

  it("leads to the page that adds one, for whoever manages the project", async () => {
    const { unmount } = renderWithApi(<Sites projectId="a1" canManage />, api({}, []));
    expect(await screen.findByText("No sites yet")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Add a site" })).toHaveAttribute(
      "href",
      "/panel/projects/a1/new-site",
    );
    await expectAccessible();
    unmount();
    renderWithApi(<Sites projectId="a1" canManage={false} />, api({}, []));
    expect(await screen.findByText("No sites yet")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Add a site" })).toBeNull();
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
    await expectAccessible();
  });
});
