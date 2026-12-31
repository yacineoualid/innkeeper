// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  AccountSchema,
  AccountState,
  type CreateAccountRequest,
  CreateAccountResponseSchema,
  type GetCurrentUserResponseSchema,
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
import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { StepUpProvider } from "../StepUp.tsx";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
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
  me: MessageInitShape<typeof GetCurrentUserResponseSchema> = { role: "owner" },
) {
  return createRouterTransport(({ service }) => {
    signedIn(service, me);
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
    expect(screen.queryByText(/Your host makes them/)).toBeNull();
  });

  it("tells a customer who makes projects", async () => {
    renderWithApi(
      <ProjectList />,
      api([], undefined, undefined, [], { customers: [{ name: "Annas" }] }),
    );
    expect(await screen.findByText(/Your host makes them for you/)).toBeInTheDocument();
  });

  it("puts projects under the customers that have them, the host's own first", async () => {
    const of = (id: string, name: string, customerId: string, customerName: string) =>
      create(AccountSchema, { ...shop, id, name, customerId, customerName });
    renderWithApi(
      <ProjectList />,
      api([
        of("p1", "bikes", "c2", "Berts Bikes"),
        of("p2", "bread", "c1", "Annas Bakery"),
        of("p3", "mine", "", ""),
        of("p4", "cakes", "c1", "Annas Bakery"),
      ]),
    );
    await screen.findByRole("heading", { name: "Your own projects" });
    expect(screen.getAllByRole("list").map((l) => l.getAttribute("aria-label"))).toEqual([
      "Projects",
      "Projects of Annas Bakery",
      "Projects of Berts Bikes",
    ]);
    const annas = screen.getByRole("list", { name: "Projects of Annas Bakery" });
    expect(
      within(annas)
        .getAllByRole("link")
        .map((l) => l.textContent),
    ).toEqual(["bread", "cakes"]);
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
  const [section, setSection] = useState("new-site");
  return (
    <>
      <button
        type="button"
        onClick={() => setSection((s) => (s === "new-site" ? "overview" : "new-site"))}
      >
        Switch
      </button>
      {/* The other page has a site open, which is not what the new one shall be. */}
      <ProjectPage id="a1" section={section} item={section === "new-site" ? "files" : "blog"} />
    </>
  );
}

describe("ProjectPage", () => {
  it("shows the overview, with the ways to begin", async () => {
    const mine = create(AccountSchema, {
      ...shop,
      permissions: ["hosting.read", "hosting.manage"],
    });
    renderWithApi(<ProjectPage id="a1" />, api([mine]));
    expect(await screen.findByRole("heading", { name: "shop" })).toBeInTheDocument();
    const ways = await screen.findByRole("region", { name: "Your first website" });
    expect(
      within(ways)
        .getAllByRole("link")
        .map((l) => l.getAttribute("href")),
    ).toEqual(["", "/files", "/other"].map((what) => `/panel/projects/a1/new-site${what}`));
    const nav = screen.getByRole("navigation", { name: "Sections of shop" });
    const links = within(nav).getAllByRole("link");
    expect(links.map((l) => [l.textContent, l.getAttribute("href")])).toEqual([
      ["Overview", "/panel/projects/a1"],
      ["Sites", "/panel/projects/a1/sites"],
      ["Domains", "/panel/projects/a1/domains"],
      ["Email", "/panel/projects/a1/email"],
      ["Apps", "/panel/projects/a1/apps"],
      ["Databases", "/panel/projects/a1/databases"],
      ["Files and access", "/panel/projects/a1/files"],
      ["Backups", "/panel/projects/a1/backups"],
      ["Security", "/panel/projects/a1/security"],
    ]);
    expect(links[0]).toHaveAttribute("aria-current", "page");
    expect(screen.queryByRole("heading", { name: "Databases" })).toBeNull();
    expect(screen.getByRole("link", { name: "All projects" })).toHaveAttribute("href", "/panel");
    expect(screen.getByRole("link", { name: "All about your plan and its use" })).toHaveAttribute(
      "href",
      "/panel/projects/a1/use",
    );
    await expectAccessible();
  });

  it("has a page about its plan and what it uses", async () => {
    renderWithApi(
      <StepUpProvider>
        <ProjectPage id="a1" section="use" />
      </StepUpProvider>,
      api(),
    );
    expect(await screen.findByText("shop (UID 100001)")).toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("Plan and use");
    expect(screen.getByText("/home/shop")).toBeInTheDocument();
    expect(screen.getByText("Server")).toBeInTheDocument();
  });

  it("says nothing of the server to a customer, and offers no change to who only reads", async () => {
    const mine = create(AccountSchema, { ...shop, nodeName: "", permissions: ["hosting.read"] });
    const customer = { customers: [{ name: "Annas", permissions: ["hosting.read"] }] };
    renderWithApi(
      <ProjectPage id="a1" section="sites" />,
      api([mine], [], undefined, [], customer),
    );
    expect(await screen.findByText("No sites yet")).toBeInTheDocument();
    expect(screen.queryByLabelText("Site name")).toBeNull();
    // They have the sections in the menu, so the page is called after the one that is open.
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("Sites");
    expect(screen.queryByRole("navigation")).toBeNull();
    expect(screen.queryByRole("link", { name: "All projects" })).toBeNull();
    cleanup();
    renderWithApi(
      <StepUpProvider>
        <ProjectPage id="a1" section="use" />
      </StepUpProvider>,
      api([mine], [], undefined, [], customer),
    );
    expect(await screen.findByText("shop (UID 100001)")).toBeInTheDocument();
    expect(screen.queryByText("Server")).toBeNull();
  });

  it("lists the sites, with a link to each that visitors can see", async () => {
    const sites = [
      create(SiteSchema, {
        id: "s1",
        name: "blog",
        projectId: "a1",
        state: SiteState.READY,
        kind: SiteKind.STATIC,
        domains: [{ name: "blog.example.com", primary: true }],
      }),
      create(SiteSchema, {
        id: "s2",
        name: "new",
        projectId: "a1",
        state: SiteState.READY,
        kind: SiteKind.STATIC,
        previewDomain: "new-shop.192-0-2-1.sslip.io",
        locked: true,
      }),
    ];
    renderWithApi(<ProjectPage id="a1" />, api([shop], undefined, undefined, sites));
    const list = await screen.findByRole("list", { name: "Sites" });
    expect(within(list).getByRole("link", { name: "blog" })).toHaveAttribute(
      "href",
      "/panel/projects/a1/sites/blog",
    );
    expect(within(list).getByRole("link", { name: "blog.example.com" })).toHaveAttribute(
      "href",
      "https://blog.example.com/",
    );
    expect(within(list).getByText("Closed to visitors")).toBeInTheDocument();
    // Its address, but no link: there is nothing to see.
    expect(within(list).getByText("new-shop.192-0-2-1.sslip.io")).toBeInTheDocument();
    expect(within(list).queryByRole("link", { name: "new-shop.192-0-2-1.sslip.io" })).toBeNull();
    await expectAccessible();
  });

  it("keeps what was begun in a section while another is open", async () => {
    const mine = create(AccountSchema, {
      ...shop,
      permissions: ["hosting.read", "hosting.manage"],
    });
    renderWithApi(<SwitchingPage />, api([mine]));
    const site = await screen.findByLabelText("Your domain");
    fireEvent.change(site, { target: { value: "half-typed" } });
    fireEvent.click(screen.getByRole("button", { name: "Switch" }));
    expect(await screen.findByText(/^Put .* first website here$/)).toBeVisible();
    expect(site).not.toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Switch" }));
    expect(screen.getByLabelText("Your domain")).toBeVisible();
    expect(screen.getByLabelText("Your domain")).toHaveValue("half-typed");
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
