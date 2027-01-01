// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import { createClient, createRouterTransport } from "@connectrpc/connect";
import {
  createTransport,
  type FindResponseSchema,
  FindService,
  FoundKind,
  FoundState,
  type GetCurrentUserResponseSchema,
  HelpPageService,
  HelpService,
  HostingService,
  MailService,
  SetupService,
  SiteService,
  WordPressService,
} from "@innkeeper/api";
import { useLocation } from "@tanstack/react-router";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { House, Mail } from "lucide-react";
import { useState } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { forgetOpened } from "../../lib/forget.ts";
import type { NavGroup } from "../../lib/nav.ts";
import { Permission } from "../../lib/session.ts";
import { Feature } from "../../lib/setup.ts";
import type { Adding } from "../../lib/windows.ts";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { Find, FindField, useFinder } from "./FindField.tsx";

type Answer = MessageInitShape<typeof FindResponseSchema>;
type Me = MessageInitShape<typeof GetCurrentUserResponseSchema>;

const menu: NavGroup[] = [
  {
    entries: [
      { label: "Home", icon: House, to: "/panel/projects/p1" },
      { label: "Email", icon: Mail, to: "/panel/projects/p1/email" },
    ],
  },
];

/** Where the page went, and what goes along. */
function Where() {
  const at = useLocation();
  return <p data-testid="where">{`${at.pathname} ${JSON.stringify(at.state.asked ?? null)}`}</p>;
}

function Page({ projectId }: { projectId?: string }) {
  const finder = useFinder();
  const [add, setAdd] = useState<Adding>();
  return (
    <>
      <FindField onOpen={() => finder.setOpen(true)} />
      <input aria-label="Another field" />
      <Find menu={menu} projectId={projectId} onAdd={setAdd} {...finder} />
      <Where />
      <p data-testid="add">{JSON.stringify(add)}</p>
    </>
  );
}

const find = vi.fn<(words: string, more: { resellerId: string; customerId: string }) => Answer>();

function show(me: Me, { projectId, at = "/panel" }: { projectId?: string; at?: string } = {}) {
  renderWithApi(
    <Page projectId={projectId} />,
    createRouterTransport(({ service }) => {
      signedIn(service, me);
      service(FindService, {
        find: ({ words, resellerId, customerId }) => find(words, { resellerId, customerId }),
      });
      service(SetupService, {
        getInstallation: () => ({
          setupFinished: true,
          features: [Feature.Commerce, Feature.Support, Feature.Customers],
        }),
      });
      service(HostingService, {
        listAccounts: () => ({
          accounts: [
            {
              id: "p1",
              name: "tulips",
              permissions: [Permission.HostingRead, Permission.HostingManage],
            },
          ],
        }),
      });
      service(SiteService, {
        listSites: () => ({
          sites: [
            {
              id: "s1",
              projectId: "p1",
              name: "shop",
              wordpress: true,
              domains: [{ name: "tulips.example", primary: true }],
            },
          ],
        }),
      });
      service(WordPressService, {
        readWordPress: () => ({ wordpress: { version: "7.0", newVersion: "7.1" } }),
      });
      service(MailService, {
        listMail: () => ({ domains: [{ id: "d1", name: "tulips.example" }], mayOpen: true }),
      });
      service(HelpService, { readHelp: () => ({ offered: true }) });
      service(HelpPageService, {
        listHelpPages: () => ({
          pages: [{ slug: "phone", language: "en", title: "Mail on a phone", begins: "" }],
        }),
      });
    }),
    at,
  );
}

const anna: Me = {
  user: { id: "anna", name: "Anna", email: "anna@tulips.example" },
  customers: [
    {
      customerId: "c1",
      name: "Annas Tulips",
      permissions: [
        Permission.BillingRead,
        Permission.BillingManage,
        Permission.PeopleRead,
        Permission.PeopleManage,
      ],
    },
  ],
};
const jonas: Me = {
  user: { id: "jonas", name: "Jonas", email: "jonas@host.example" },
  role: "owner",
  permissions: Object.values(Permission),
};

const orders = {
  kind: FoundKind.MAILBOX,
  id: "m1",
  name: "orders@tulips.example",
  projectId: "p1",
  fit: 3,
};
const tulips = {
  kind: FoundKind.CUSTOMER,
  id: "c1",
  name: "Annas Tulips",
  count: 1,
  customerId: "c1",
  fit: 1,
};

async function open() {
  await screen.findByRole("button", { name: "Find or do" });
  fireEvent.keyDown(window, { key: "k", ctrlKey: true });
  return screen.findByRole("combobox", { name: "What do you want to find or do?" });
}
async function type(words: string) {
  const field = await open();
  fireEvent.change(field, { target: { value: words } });
  return field;
}
const groups = () =>
  screen.getAllByRole("group").map((g) => [
    g.querySelector("p")?.textContent,
    ...within(g)
      .getAllByRole("option")
      .map((o) => o.querySelector("[class*=font-medium]")?.textContent),
  ]);

describe("Find or do", () => {
  beforeEach(() => {
    find.mockReset().mockReturnValue({});
    forgetOpened();
  });

  it("opens with Ctrl K, and has what people come for before they type", async () => {
    show(anna, { projectId: "p1" });
    const field = await open();
    expect(field).toHaveFocus();
    await screen.findByRole("option", { name: /^Edit shop in WordPress/ });
    await screen.findByRole("option", { name: /^Ask for help/ });
    expect(groups()).toEqual([
      [
        "Often done",
        "Edit shop in WordPress",
        "Add a mailbox",
        "Take shop back to an earlier day",
        "Ask for help",
      ],
    ]);
    await expectAccessible();
    // Nobody was asked for anything yet.
    expect(find).not.toHaveBeenCalled();
  });

  it("leaves the keys of a terminal and of another dialog alone", async () => {
    show(anna);
    await screen.findByRole("button", { name: "Find or do" });
    const other = screen.getByLabelText("Another field");
    const terminal = document.createElement("div");
    terminal.className = "xterm";
    terminal.append(document.createElement("textarea"));
    document.body.append(terminal);
    fireEvent.keyDown(terminal.firstElementChild as Element, { key: "k", ctrlKey: true });
    expect(screen.queryByRole("dialog")).toBeNull();
    terminal.remove();
    fireEvent.keyDown(other, { key: "k" });
    expect(screen.queryByRole("dialog")).toBeNull();
    fireEvent.keyDown(other, { key: "K", ctrlKey: true });
    expect(await screen.findByRole("dialog")).toBeVisible();
  });

  it("finds what to do and where to go at once, and the rest below it", async () => {
    find.mockReturnValue({ found: [orders] });
    show(anna, { projectId: "p1" });
    await type("mail");
    await screen.findByRole("option", { name: /^orders@/ });
    await screen.findByRole("option", { name: /^Mail on a phone/ });
    expect(groups()).toEqual([
      [
        "Do",
        "Add a mailbox",
        "Bring mailboxes from another provider",
        "Forward an address to somebody",
      ],
      ["Go to", "Email", "orders@tulips.example"],
      ["Read", "Mail on a phone"],
    ]);
    expect(find).toHaveBeenCalledExactlyOnceWith("mail", { resellerId: "", customerId: "" });
    expect(screen.getByRole("status")).toHaveTextContent("6 results");
    await expectAccessible();
  });

  it("asks once somebody has stopped typing, and for no single letter", async () => {
    show(anna);
    const field = await type("t");
    await new Promise((r) => setTimeout(r, 250));
    expect(find).not.toHaveBeenCalled();
    for (const words of ["tu", "tul", "tulip"]) {
      fireEvent.change(field, { target: { value: words } });
    }
    await waitFor(() => expect(find).toHaveBeenCalled());
    expect(find.mock.calls.map(([words]) => words)).toEqual(["tulip"]);
  });

  it("opens the window with what is left over in it", async () => {
    show(anna, { projectId: "p1" });
    await type("mailbox Lea");
    const option = await screen.findByRole("option", {
      name: /^Add the mailbox lea@tulips\.example/,
    });
    expect(option).toHaveAttribute("aria-selected", "true");
    // The field is another one since the rest of it has come.
    fireEvent.keyDown(screen.getByRole("combobox"), { key: "Enter" });
    // It opens over the page on which one is.
    await waitFor(() =>
      expect(screen.getByTestId("add")).toHaveTextContent(
        JSON.stringify({
          what: "mailbox",
          projectId: "p1",
          domain: "tulips.example",
          name: "lea",
        }),
      ),
    );
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.getByTestId("where")).toHaveTextContent("/panel null");
  });

  it("counts Enter that comes before anything is found", async () => {
    show(anna, { projectId: "p1" });
    await screen.findByRole("button", { name: "Find or do" });
    // Nothing is known of the project yet.
    fireEvent.keyDown(window, { key: "k", ctrlKey: true });
    fireEvent.change(screen.getByRole("combobox"), { target: { value: "site winter" } });
    fireEvent.keyDown(screen.getByRole("combobox"), { key: "Enter" });
    await waitFor(() => expect(screen.getByTestId("where")).toHaveTextContent(/"fill":"winter"/));
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("does not open what was found for other words", async () => {
    find.mockImplementation((words: string) => (words === "orders" ? { found: [orders] } : {}));
    show(anna, { projectId: "p1" });
    await type("orders");
    await screen.findByRole("option", { name: /^orders@/ });
    // It is there until something else is found. Whoever types on and presses Enter does not mean it.
    const field = screen.getByRole("combobox");
    fireEvent.change(field, { target: { value: "site winter" } });
    expect(screen.getByRole("option", { name: /^orders@/ })).toBeVisible();
    fireEvent.keyDown(field, { key: "Enter" });
    await waitFor(() => expect(screen.getByTestId("where")).toHaveTextContent(/"fill":"winter"/));
  });

  it("offers to ask whoever finds nothing", async () => {
    show(anna, { projectId: "p1" });
    await type("gift cards");
    await screen.findByText("Nothing here has that name");
    expect(groups()).toEqual([
      ["Nothing here has that name", "Ask us about “gift cards”", "All help pages"],
    ]);
    fireEvent.click(screen.getByRole("option", { name: /^Ask us/ }));
    await waitFor(() =>
      expect(screen.getByTestId("where")).toHaveTextContent(/^\/panel\/help .*"fill":"gift cards"/),
    );
  });

  it("goes into a site, and says what there is to do with it", async () => {
    find.mockReturnValue({
      found: [{ kind: FoundKind.SITE, id: "s1", name: "shop", projectId: "p1", fit: 0 }],
    });
    show(anna);
    const field = await type("shop");
    await screen.findByRole("option", { name: /^shop/ });
    fireEvent.keyDown(field, { key: "ArrowRight" });
    await screen.findByRole("option", { name: /^Edit it in WordPress/ });
    await screen.findByRole("option", { name: /^Update one thing ?, ?WordPress/ });
    expect(field).toHaveValue("");
    expect(groups()[1]?.slice(0, 5)).toEqual([
      "Go to",
      "Its page",
      "Its files",
      "Address",
      "What it runs",
    ]);
    fireEvent.change(field, { target: { value: "php" } });
    expect(groups()).toEqual([["Go to", "What it runs"]]);
    fireEvent.change(field, { target: { value: "" } });
    fireEvent.keyDown(field, { key: "Backspace" });
    expect(await screen.findByText("Often done")).toBeVisible();
  });

  it("finds customers for the host, and what to do with one", async () => {
    find.mockImplementation((_, { customerId }) =>
      customerId
        ? {
            found: [
              {
                kind: FoundKind.SITE,
                id: "s1",
                name: "shop",
                projectId: "p1",
                fit: 3,
                state: FoundState.UP,
              },
            ],
            inside: {
              sites: 1,
              mailboxes: 3,
              bills: 14,
              waiting: 1,
              projects: [{ id: "p1", name: "tulips", plan: "Medium" }],
            },
          }
        : { found: [tulips] },
    );
    show(jonas, { at: "/console" });
    const field = await type("tul");
    await screen.findByRole("option", { name: /^Annas Tulips/ });
    fireEvent.keyDown(field, { key: "ArrowRight" });
    await screen.findByRole("option", { name: /^3 mailboxes/ });
    expect(find).toHaveBeenLastCalledWith("", { resellerId: "", customerId: "c1" });
    expect(groups()).toEqual([
      ["Do", "Look as Annas Tulips sees it", "Write to them", "Write a bill", "Change the plan"],
      ["Go to", "shop", "3 mailboxes", "1 ticket waits", "14 bills", "Their page"],
    ]);
    await expectAccessible();
    fireEvent.keyDown(field, { key: "Enter" });
    await waitFor(() =>
      expect(screen.getByTestId("where")).toHaveTextContent(
        '/console/customers/c1 {"show":"Look as this customer"}',
      ),
    );
  });

  it("offers only what a role allows", async () => {
    show(
      { ...jonas, permissions: [Permission.CustomersRead, Permission.SupportRead] },
      { at: "/console" },
    );
    const field = await type("add");
    await screen.findByRole("option", { name: /^Servers.*guide$/ });
    expect(groups().map(([kind]) => kind)).toEqual(["Read"]);
    fireEvent.change(field, { target: { value: "moss" } });
    await screen.findByText("Nothing here has that name");
    expect(groups()).toEqual([["Nothing here has that name", "Look through the guides"]]);
  });

  it("looks among the customers of a reseller on their side, and among one's own in the panel", async () => {
    const rita: Me = {
      user: { id: "rita", name: "Rita", email: "rita@agency.example" },
      customers: [
        {
          customerId: "r1",
          name: "Agency",
          reseller: true,
          resellerPermissions: [Permission.CustomersRead],
        },
      ],
    };
    show(rita, { at: "/console" });
    await type("tulips");
    await waitFor(() =>
      expect(find).toHaveBeenCalledWith("tulips", { resellerId: "r1", customerId: "" }),
    );
  });

  it("has what was opened lately, and for whoever looks as a customer nothing of it", async () => {
    find.mockReturnValue({ found: [orders] });
    show(anna, { projectId: "p1" });
    let field = await type("orders");
    await screen.findByRole("option", { name: /^orders@/ });
    fireEvent.keyDown(field, { key: "Enter" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    field = await open();
    expect(field).toHaveValue("");
    await screen.findByText("You opened lately");
    expect(groups()[0]).toEqual(["You opened lately", "orders@tulips.example"]);
  });

  it("sends what is typed in the body of a request, and never in an address", async () => {
    const seen: [string, string, string][] = [];
    vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
      const r = input instanceof Request ? input : new Request(input, init);
      seen.push([r.url, r.method, await r.text()]);
      return Response.json({});
    });
    await createClient(FindService, createTransport("https://panel.example/rpc")).find({
      words: "secret-word",
    });
    vi.unstubAllGlobals();
    expect(seen).toHaveLength(1);
    expect(seen[0]?.slice(0, 2)).toEqual([
      "https://panel.example/rpc/innkeeper.find.v1.FindService/Find",
      "POST",
    ]);
    expect(seen[0]?.[2]).toContain("secret-word");
  });

  it("says so if the search does not work, and still has the rest", async () => {
    find.mockImplementation(() => {
      throw new Error("down");
    });
    show(anna, { projectId: "p1" });
    await type("mail");
    expect(await screen.findByText(/internal error/i)).toBeVisible();
    expect(screen.getByRole("option", { name: /^Add a mailbox/ })).toBeVisible();
  });
});
