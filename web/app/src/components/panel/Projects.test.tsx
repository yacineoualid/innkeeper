// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  AccountSchema,
  AccountState,
  AuthService,
  type CreateAccountRequest,
  CreateAccountResponseSchema,
  GetCurrentUserResponseSchema,
  HostingService,
  LimitsSchema,
  ListAccountsResponseSchema,
  ListSitesResponseSchema,
  ServerSchema,
  type Site,
  SiteKind,
  SiteSchema,
  SiteService,
  SiteState,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { NewProject } from "./NewProject.tsx";
import { ProjectList } from "./ProjectList.tsx";
import { ProjectPage } from "./ProjectPage.tsx";

const shop = create(AccountSchema, {
  id: "a1",
  name: "shop",
  uid: 100001,
  home: "/home/shop",
  nodeName: "main",
  state: AccountState.READY,
  limits: create(LimitsSchema, { cpuPercent: 100, memoryBytes: 1024n ** 3n, processes: 200 }),
  createdAt: timestampFromDate(new Date("2026-12-18T12:00:00Z")),
});

function api(
  accounts = [shop],
  servers = [create(ServerSchema, { id: "n1", name: "main", online: true })],
  onCreate = vi.fn(),
  sites: Site[] = [],
  permissions: string[] = [],
) {
  return createRouterTransport(({ service }) => {
    service(AuthService, {
      getCurrentUser: () => create(GetCurrentUserResponseSchema, { permissions }),
    });
    service(HostingService, {
      listAccounts: () => create(ListAccountsResponseSchema, { accounts, servers }),
      createAccount: (req: CreateAccountRequest) => {
        onCreate(req);
        return create(CreateAccountResponseSchema, {
          account: create(AccountSchema, { id: "a2", name: req.name }),
        });
      },
    });
    service(SiteService, { listSites: () => create(ListSitesResponseSchema, { sites }) });
  });
}

describe("ProjectList", () => {
  it("lists the projects with their state and server", async () => {
    renderWithApi(<ProjectList />, api());
    const list = await screen.findByRole("list", { name: "Projects" });
    const item = within(list).getByRole("listitem");
    expect(within(item).getByRole("link", { name: "shop" })).toHaveAttribute(
      "href",
      "/panel/projects/a1",
    );
    expect(within(item).getByText("Ready")).toBeInTheDocument();
    expect(within(item).getByText(/^main · /)).toBeInTheDocument();
    await expectAccessible();
  });

  it("says when there are none", async () => {
    renderWithApi(<ProjectList />, api([]));
    expect(await screen.findByText("No projects yet")).toBeInTheDocument();
  });
});

describe("NewProject", () => {
  it("checks the name, then creates the project with the default limits", async () => {
    const onCreate = vi.fn();
    renderWithApi(<NewProject />, api([shop], undefined, onCreate));
    const name = await screen.findByLabelText("Name");
    fireEvent.change(name, { target: { value: "Bad Name" } });
    fireEvent.click(screen.getByRole("button", { name: "Create project" }));
    expect(
      await screen.findByText("Use 3 to 16 lowercase letters and digits, starting with a letter."),
    ).toBeInTheDocument();
    expect(onCreate).not.toHaveBeenCalled();
    await expectAccessible();

    fireEvent.change(name, { target: { value: "blog" } });
    fireEvent.click(screen.getByRole("button", { name: "Create project" }));
    await waitFor(() => expect(onCreate).toHaveBeenCalled());
    const req = onCreate.mock.calls[0]?.[0] as CreateAccountRequest;
    expect(req.name).toBe("blog");
    expect(req.limits).toBeUndefined();
    expect(req.nodeId).toBe("");
  });

  it("says when there is no web server", async () => {
    renderWithApi(<NewProject />, api([], []));
    expect(await screen.findByText(/has none yet/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Create project" })).not.toBeInTheDocument();
  });
});

/** A page that goes from one section to another, as the router has it. */
function SwitchingPage() {
  const [section, setSection] = useState("sites");
  return (
    <>
      <button
        type="button"
        onClick={() => setSection((s) => (s === "sites" ? "overview" : "sites"))}
      >
        Switch
      </button>
      <ProjectPage id="a1" section={section} />
    </>
  );
}

describe("ProjectPage", () => {
  it("shows the overview, with the ways to begin and the resources", async () => {
    renderWithApi(<ProjectPage id="a1" />, api());
    expect(await screen.findByRole("heading", { name: "shop" })).toBeInTheDocument();
    expect(await screen.findByText("Nothing here yet")).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Sections of shop" });
    const links = within(nav).getAllByRole("link");
    expect(links.map((l) => [l.textContent, l.getAttribute("href")])).toEqual([
      ["Overview", "/panel/projects/a1"],
      ["Sites", "/panel/projects/a1/sites"],
      ["Apps", "/panel/projects/a1/apps"],
      ["Databases", "/panel/projects/a1/databases"],
      ["Files and access", "/panel/projects/a1/files"],
      ["Backups", "/panel/projects/a1/backups"],
    ]);
    expect(links[0]).toHaveAttribute("aria-current", "page");
    expect(screen.queryByRole("heading", { name: "Databases" })).toBeNull();
    expect(screen.getByText("shop (UID 100001)")).toBeInTheDocument();
    expect(screen.getByText("/home/shop")).toBeInTheDocument();
    expect(screen.getByText("1.0 GiB")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "All projects" })).toHaveAttribute("href", "/panel");
    await expectAccessible();
  });

  it("lists the sites with their addresses, but none for a closed one", async () => {
    const sites = [
      create(SiteSchema, {
        id: "s1",
        name: "blog",
        state: SiteState.READY,
        kind: SiteKind.STATIC,
        domains: [{ name: "blog.example.com", primary: true }],
      }),
      create(SiteSchema, {
        id: "s2",
        name: "new",
        state: SiteState.READY,
        kind: SiteKind.STATIC,
        previewDomain: "new-shop.192-0-2-1.sslip.io",
        locked: true,
      }),
    ];
    renderWithApi(<ProjectPage id="a1" />, api([shop], undefined, undefined, sites));
    const list = await screen.findByRole("list", { name: "At a glance" });
    expect(within(list).getByRole("link", { name: "blog" })).toHaveAttribute(
      "href",
      "/panel/projects/a1/sites",
    );
    expect(within(list).getByRole("link", { name: "blog.example.com" })).toHaveAttribute(
      "href",
      "https://blog.example.com/",
    );
    expect(within(list).getByText("Closed to visitors")).toBeInTheDocument();
    expect(within(list).queryByText("new-shop.192-0-2-1.sslip.io")).toBeNull();
    await expectAccessible();
  });

  it("keeps what was begun in a section while another is open", async () => {
    renderWithApi(<SwitchingPage />, api(undefined, undefined, undefined, [], ["hosting.manage"]));
    const site = await screen.findByLabelText("Site name");
    fireEvent.change(site, { target: { value: "half-typed" } });
    fireEvent.click(screen.getByRole("button", { name: "Switch" }));
    expect(await screen.findByText("Nothing here yet")).toBeVisible();
    expect(site).not.toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Switch" }));
    expect(screen.getByLabelText("Site name")).toBeVisible();
    expect(screen.getByLabelText("Site name")).toHaveValue("half-typed");
  });

  it("says when there is no such section", async () => {
    renderWithApi(<ProjectPage id="a1" section="settings" />, api());
    expect(await screen.findByText(/There is no such section/)).toBeInTheDocument();
  });

  it("says when the project is gone", async () => {
    renderWithApi(<ProjectPage id="nope" />, api());
    expect(await screen.findByText(/does not exist, or it was removed/)).toBeInTheDocument();
  });
});
