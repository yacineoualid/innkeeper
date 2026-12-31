// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { createClient, createRouterTransport } from "@connectrpc/connect";
import { TransportProvider } from "@connectrpc/connect-query";
import {
  AccountSchema,
  AccountState,
  AuthService,
  DeskService,
  GetCurrentUserResponseSchema,
  GetInstallationResponseSchema,
  HostingService,
  ListAccountsResponseSchema,
  ListNeedsResponseSchema,
  ListPlacesResponseSchema,
  NeedService,
  type OpenNeedSchema,
  PlaceService,
  SetupService,
} from "@innkeeper/api";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, createRouter, RouterProvider } from "@tanstack/react-router";
import { act, configure, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { expectAccessible } from "./components/test-utils.tsx";
import { noteChange } from "./lib/changes.ts";
import { Permission } from "./lib/session.ts";
import { routeTree } from "./routeTree.gen.ts";

// The whole app takes a moment when it is opened for the first time.
configure({ asyncUtilTimeout: 5_000 });

type Me = Omit<MessageInitShape<typeof GetCurrentUserResponseSchema>, "$typeName" | "$unknown">;
type Project = MessageInitShape<typeof AccountSchema>;
type Waits = MessageInitShape<typeof OpenNeedSchema>;

const user = { id: "u1", name: "Anna Berg", email: "anna@example.com" };
const customer = (id: string, name: string, permissions: string[] = []) => ({
  customerId: id,
  name,
  permissions: [Permission.HostingRead, ...permissions],
});
const project = (id: string, name: string, more: Project = {}): Project => ({
  id,
  name,
  state: AccountState.READY,
  customerId: "c1",
  customerName: "Annas Tulips",
  planName: "Medium",
  permissions: [Permission.HostingRead],
  ...more,
});

/** The whole app at an address, for somebody with these projects. What is not answered here fails. */
function open(at: string, me: Me, projects: Project[] = [], free = 0, needs: Waits[] = []) {
  const transport = createRouterTransport(
    ({ service }) => {
      service(DeskService, {
        // Somebody answers, and so one thing less waits.
        answerTicket: () => {
          needs.shift();
          return {};
        },
      });
      service(AuthService, {
        getCurrentUser: () =>
          create(GetCurrentUserResponseSchema, {
            user,
            emailConfirmed: true,
            hasPasskey: true,
            ...me,
          }),
      });
      service(SetupService, {
        getInstallation: () =>
          create(GetInstallationResponseSchema, {
            setupFinished: true,
            features: ["customers", "commerce"],
          }),
      });
      service(HostingService, {
        listAccounts: () =>
          create(ListAccountsResponseSchema, {
            accounts: projects.map((p) => create(AccountSchema, p)),
          }),
      });
      service(NeedService, {
        listNeeds: () =>
          create(ListNeedsResponseSchema, { needs: needs.map((n) => ({ count: 1, ...n })) }),
      });
      service(PlaceService, {
        listPlaces: () =>
          create(ListPlacesResponseSchema, {
            places: [
              {
                planId: "p",
                planName: "Small",
                places: projects.length + free,
                taken: projects.length,
              },
            ],
          }),
      });
    },
    { transport: { interceptors: [noteChange] } },
  );
  const router = createRouter({
    routeTree,
    history: createMemoryHistory({ initialEntries: [at] }),
  });
  render(
    <TransportProvider transport={transport}>
      <QueryClientProvider
        client={
          new QueryClient({ defaultOptions: { queries: { staleTime: 30_000, retry: false } } })
        }
      >
        <RouterProvider router={router} />
      </QueryClientProvider>
    </TransportProvider>,
  );
  return Object.assign(router, { transport });
}

const menu = (name = "Customer panel") => screen.findByRole("navigation", { name });
const names = (nav: HTMLElement) =>
  within(nav)
    .getAllByRole("link")
    .map((l) => l.textContent);
const openOne = (nav: HTMLElement) =>
  within(nav)
    .getAllByRole("link")
    .filter((l) => l.getAttribute("aria-current") === "page")
    .map((l) => l.textContent);

const asked = new Set<() => void>();
/** Has the window be as wide as a computer's, or as narrow as a phone's. */
function wide(is: boolean) {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: query.includes("min-width") && is,
    addEventListener: (_: string, tell: () => void) => asked.add(tell),
    removeEventListener: (_: string, tell: () => void) => asked.delete(tell),
  }));
  act(() => {
    for (const tell of asked) tell();
  });
}

beforeEach(() => {
  sessionStorage.clear();
  wide(true);
});
afterEach(() => vi.unstubAllGlobals());

const anna: Me = { customers: [customer("c1", "Annas Tulips", [Permission.ProjectsMake])] };

describe("the frame for a customer", () => {
  it("leads whoever has one project to it, and speaks of no other", async () => {
    const router = open("/panel", anna, [project("p1", "tulips")]);
    expect(await screen.findByRole("heading", { name: /^Good /, level: 1 })).toBeVisible();
    expect(router.state.location.pathname).toBe("/panel/projects/p1");
    const nav = await menu();
    expect(names(nav)).toEqual([
      "Home",
      "Sites",
      "Email",
      "Domains",
      "Apps and databases",
      "Files and access",
      "Backups",
      "Security",
    ]);
    expect(openOne(nav)).toEqual(["Home"]);
    expect(screen.queryByRole("button", { name: /Go to another one/ })).toBeNull();
    expect(screen.queryByText(/project/i, { selector: "nav *" })).toBeNull();
    await expectAccessible();
  });

  it("does not lead to a project that goes", async () => {
    const going = project("p1", "tulips", { state: AccountState.REMOVING });
    const router = open("/panel", anna, [going]);
    expect(await screen.findByRole("list", { name: "Projects" })).toBeVisible();
    expect(router.state.location.pathname).toBe("/panel");
  });

  it("does not lead away from the list once the other project is gone", async () => {
    const all = [project("p1", "tulips"), project("p2", "roses", { state: AccountState.REMOVING })];
    const router = open("/panel", anna, all);
    await screen.findByRole("list", { name: "Projects" });
    const links = () =>
      within(screen.getByRole("list", { name: "Projects" })).getAllByRole("link").length;
    expect(links()).toBe(2);
    all.pop();
    await waitFor(() => expect(links()).toBe(1), { timeout: 5_000 });
    expect(router.state.location.pathname).toBe("/panel");
  }, 15_000);

  it("has a way to another project for whoever has a place for one", async () => {
    const router = open("/panel", anna, [project("p1", "tulips")], 1);
    const here = await screen.findByRole("button", { name: /tulips.*Go to another one/ });
    fireEvent.keyDown(here, { key: "Enter" });
    fireEvent.click(await screen.findByRole("menuitem", { name: "New project" }));
    expect(await screen.findByRole("heading", { name: "Projects", level: 1 })).toBeVisible();
    expect(router.state.location.search).toEqual({ list: true });
    expect(await screen.findByRole("button", { name: "Create project" })).toBeVisible();
  });

  it("goes from one project to another, and keeps which on other pages", async () => {
    const both = [
      project("p1", "tulips"),
      project("p2", "bikes", { customerId: "c2", customerName: "Berts Bikes" }),
    ];
    const me = {
      customers: [
        customer("c1", "Annas Tulips", [Permission.PeopleRead]),
        customer("c2", "Berts Bikes"),
      ],
    };
    const router = open("/panel", me, both);
    // Whoever has several chooses first.
    expect(await screen.findByRole("heading", { name: "Projects", level: 1 })).toBeVisible();
    expect(names(await menu())).toEqual(["Projects", "People"]);
    fireEvent.click(screen.getByRole("link", { name: "tulips" }));
    const here = await screen.findByRole("button", { name: /tulips.*Annas Tulips/ });
    fireEvent.keyDown(here, { key: "Enter" });
    expect(
      (await screen.findAllByRole("menuitemradio")).map((i) => [
        i.textContent,
        i.getAttribute("aria-checked"),
      ]),
    ).toEqual([
      ["bikesBerts Bikes", "false"],
      ["tulipsAnnas Tulips", "true"],
    ]);
    fireEvent.click(screen.getByRole("menuitemradio", { name: /bikes/ }));
    expect(await screen.findByRole("button", { name: /bikes.*Go to another one/ })).toBeVisible();
    expect(router.state.location.pathname).toBe("/panel/projects/p2");
    fireEvent.click(within(await menu()).getByRole("link", { name: "People" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/panel/people"));
    expect(await screen.findByRole("button", { name: /bikes.*Go to another one/ })).toBeVisible();
    expect(openOne(await menu())).toEqual(["People"]);
    expect(names(await menu())).toContain("Sites");
  });

  it("lights what waits where it is settled, and the way to another project", async () => {
    const at = (project: string, section: string, count = 1): Waits => ({
      id: `${project}${section}`,
      title: `Something about ${section}`,
      action: "Look at it",
      link: `/panel/projects/${project}/${section}`,
      count,
    });
    open("/panel/projects/p1/sites", anna, [project("p1", "tulips"), project("p2", "roses")], 0, [
      at("p1", "email", 2),
      at("p1", "backups"),
      at("p2", "sites", 3),
    ]);
    const nav = await menu();
    const email = await within(nav).findByRole("link", { name: "Email" });
    await waitFor(() => expect(email).toHaveAccessibleDescription("2 waiting"));
    expect(within(nav).getByRole("link", { name: "Backups" })).toHaveAccessibleDescription(
      "1 waiting",
    );
    expect(within(nav).getByRole("link", { name: "Sites" })).not.toHaveAccessibleDescription();
    expect(
      screen.getByRole("button", { name: /3 waiting in others.*Go to another one$/ }),
    ).toBeVisible();
  });

  it("puts a lamp out as soon as something is settled, wherever on the page", async () => {
    const waits: Waits[] = [
      { id: "a", title: "A thing", action: "Look at it", link: "/panel/projects/p1/email" },
    ];
    const transport = open(
      "/panel/projects/p1/sites",
      anna,
      [project("p1", "t")],
      0,
      waits,
    ).transport;
    const nav = await menu();
    const email = await within(nav).findByRole("link", { name: "Email" });
    await waitFor(() => expect(email).toHaveAccessibleDescription("1 waiting"));
    await createClient(DeskService, transport).answerTicket({});
    await waitFor(() => expect(email).not.toHaveAccessibleDescription());
  });

  it("has tabs where pages belong together", async () => {
    open("/panel/projects/p1/databases", anna, [project("p1", "tulips")]);
    const tabs = await screen.findByRole("navigation", { name: "Sections of Apps and databases" });
    expect(names(tabs)).toEqual(["Apps", "Databases"]);
    expect(openOne(tabs)).toEqual(["Databases"]);
    expect(openOne(await menu())).toEqual(["Apps and databases"]);
    expect(await screen.findByRole("heading", { name: "Databases", level: 1 })).toBeVisible();
  });

  it("is a bar on a phone, with the rest behind a button", async () => {
    wide(false);
    open("/panel/projects/p1/files", anna, [project("p1", "tulips")]);
    const bar = await screen.findByRole("navigation", { name: "Customer panel, in short" });
    expect(names(bar)).toEqual(["Home", "Sites", "Email", "Domains"]);
    expect(openOne(bar)).toEqual([]);
    await expectAccessible();
    fireEvent.click(within(bar).getByRole("button", { name: "More" }));
    const sheet = await screen.findByRole("dialog", { name: "Customer panel" });
    const all = within(sheet).getByRole("navigation", { name: "Customer panel" });
    expect(openOne(all)).toEqual(["Files and access"]);
    expect(within(sheet).getByRole("button", { name: /^Colour theme/ })).toBeVisible();
    await expectAccessible();
    // Going somewhere closes it.
    fireEvent.click(within(all).getByRole("link", { name: "Backups" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(await screen.findByRole("heading", { name: "Backups", level: 1 })).toBeVisible();
  });
});

describe("the frame of a window that changes", () => {
  it("keeps what somebody has typed", async () => {
    open("/panel?list=true", anna, [project("p1", "tulips")], 1);
    fireEvent.change(await screen.findByLabelText("Name"), { target: { value: "bikes" } });
    wide(false);
    expect(await screen.findByRole("navigation", { name: /, in short$/ })).toBeVisible();
    expect(screen.getByLabelText("Name")).toHaveValue("bikes");
    wide(true);
    expect(await menu()).toBeVisible();
    expect(screen.getByLabelText("Name")).toHaveValue("bikes");
  });
});

describe("the frame for others", () => {
  it("is the console's for the staff, also where they look after a project", async () => {
    const jonas = { role: "owner", permissions: Object.values(Permission) };
    open("/panel/projects/p1/email", jonas, [project("p1", "tulips")]);
    const nav = await menu("Admin console");
    expect(openOne(nav)).toEqual(["Projects"]);
    // Pages have lists called "Servers" and "Customers". Those of the menu are groups.
    expect(within(nav).getByRole("group", { name: "Servers" })).toBeVisible();
    expect(within(nav).queryByRole("list", { name: "Servers" })).toBeNull();
    // Its sections are above the page, and none of the tabs of the entry with them.
    const tabs = await screen.findByRole("navigation", { name: "Sections of tulips" });
    expect(openOne(tabs)).toEqual(["Email"]);
    expect(screen.getAllByRole("navigation")).toHaveLength(2);
    expect(screen.getByRole("link", { name: "All projects" })).toBeVisible();
  });

  it("has a reseller's people choose for whom they work", async () => {
    const works = (id: string, name: string) => ({
      ...customer(id, name),
      reseller: true,
      resellerPermissions: [Permission.CustomersRead],
    });
    open("/console", { customers: [works("a", "Rosas Agency"), works("b", "Studio Kern")] });
    const nav = await menu("Your customers");
    expect(names(nav)).toEqual(["Overview", "Customers", "What is your own"]);
    fireEvent.keyDown(await screen.findByRole("button", { name: /Rosas Agency.*Go to/ }), {
      key: "Enter",
    });
    fireEvent.click(await screen.findByRole("menuitemradio", { name: "Studio Kern" }));
    expect(await screen.findByRole("button", { name: /Studio Kern.*Go to/ })).toBeVisible();
  });
});
