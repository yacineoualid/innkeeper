// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  AccountSchema,
  AccountState,
  BackupService,
  BackupState,
  BringService,
  LatelyActor,
  LatelyService,
  LimitKind,
  MonitorService,
  NeedService,
  PlanService,
  SitePicture,
  type SiteSchema,
  SiteService,
  SiteState,
  WordPressService,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi, signedIn } from "../../test-utils.tsx";
import { HomeHead, ProjectHome } from "./Home.tsx";

type SiteInit = MessageInitShape<typeof SiteSchema>;

const project = create(AccountSchema, {
  id: "a1",
  name: "tulips",
  state: AccountState.READY,
  permissions: ["projects.make"],
});
const problem = "it answered 500 (Internal Server Error)";

const site = (name: string, own: SiteInit = {}): SiteInit => ({
  id: `s-${name}`,
  name,
  projectId: "a1",
  state: SiteState.READY,
  previewDomain: `${name}.203-0-113-10.sslip.io`,
  picture: SitePicture.PAGE,
  color: "#8A5A2B",
  wordpress: true,
  ...own,
});

function home(sites: SiteInit[], down: string[] = [], canManage = true, needs = 0) {
  const asked: unknown[] = [];
  const transport = createRouterTransport(({ service }) => {
    signedIn(service, { user: { name: "Anna Berg" }, customers: [{ customerId: "c1" }] });
    service(SiteService, { listSites: () => ({ sites }) });
    service(NeedService, {
      listNeeds: () => ({ needs: Array.from({ length: needs }, (_, i) => ({ id: `n${i}` })) }),
    });
    service(MonitorService, {
      listSiteTraffic: () => ({
        sites: sites.map((s) => ({
          siteId: s.id,
          watched: true,
          health: { problem: down.includes(s.name ?? "") ? problem : "" },
        })),
      }),
      listPageViews: () => ({
        sites: sites.map((s) => ({
          siteId: s.id,
          days: Array.from({ length: 14 }, (_, i) => BigInt(1000 + i * 100)),
        })),
      }),
    });
    service(BackupService, {
      listBackups: () => ({
        nightly: true,
        place: { name: "s3" },
        backups:
          sites.length === 0
            ? []
            : [{ id: "b", state: BackupState.SUCCEEDED, startedAt: timestampFromDate(new Date()) }],
      }),
    });
    service(PlanService, {
      readProjectLimits: () => ({
        limits: {
          limits: [
            { kind: LimitKind.SITES, most: 5n, used: BigInt(sites.length) },
            { kind: LimitKind.CPU, most: 100n, used: 3n },
            { kind: LimitKind.MAILBOXES, used: 3n },
          ],
        },
      }),
    });
    service(LatelyService, {
      listLately: (r) => {
        asked.push(["lately", r.limit]);
        return {
          happenings: [
            {
              id: "1",
              at: timestampFromDate(new Date()),
              actor: LatelyActor.YOU,
              brief: "updated shop",
            },
          ],
        };
      },
    });
    service(BringService, { readBringing: () => ({}) });
    let reads = 0;
    service(WordPressService, {
      // A server reads a project's sites one at a time, and that takes it a while.
      readWordPress: async (r) => {
        asked.push(["read", r.siteId]);
        if (reads > 0) throw new ConnectError("the server is busy", Code.ResourceExhausted);
        reads++;
        await new Promise((resolve) => setTimeout(resolve, 100));
        reads--;
        return {
          wordpress: {
            version: "7.0",
            newVersion: "7.0.1",
            administrators: [
              { login: gone.length > 0 ? "carl" : "bert", displayName: "Bert Moor" },
              { login: "anna", displayName: gone.length > 0 ? "Somebody" : "Anna Berg" },
            ],
          },
        };
      },
      signInToWordPress: (r) => {
        asked.push(["sign in", r.siteId, r.login]);
        if (gone.includes(r.login)) {
          throw new ConnectError("WordPress has no such administrator", Code.NotFound);
        }
        return { url: "https://shop.example/.innkeeper/login", ticket: "T" };
      },
    });
  });
  const view = renderWithApi(
    <main>
      <HomeHead project={project} />
      <ProjectHome project={project} canManage={canManage} />
    </main>,
    transport,
  );
  return { asked, ...view };
}

/** Administrators that are no more. */
const gone: string[] = [];

const title = () => screen.findByRole("heading", { level: 1 });

afterEach(() => {
  vi.restoreAllMocks();
  gone.length = 0;
});

describe("Home", () => {
  it("has four ways to a first website", async () => {
    home([]);
    const ways = await screen.findByRole("region", { name: "Your first website" });
    expect(await title()).toHaveTextContent("Welcome, Anna");
    await within(ways).findByText("I have a site elsewhere");
    expect(
      within(ways)
        .getAllByRole("link")
        .map((l) => l.getAttribute("href")?.split("/").at(-1)),
    ).toEqual(["new-site", "bring", "files", "other"]);
    expect(await screen.findByText(/^From tonight on, there is a copy/)).toBeVisible();
    await expectAccessible();
  });

  it("says that the place is ready, and what needs somebody", async () => {
    home([], [], true, 1);
    expect(await screen.findByText("Your place is ready. One thing needs you.")).toBeVisible();
  });

  it("offers nothing to begin with to whoever may only look", async () => {
    home([], [], false);
    expect(await screen.findByText("There is no website in this project yet.")).toBeVisible();
    expect(screen.queryByRole("region", { name: "Your first website" })).toBeNull();
  });

  it("shows one site, its updates, and what is around it", async () => {
    const { container } = home([site("shop")]);
    expect(await screen.findByRole("heading", { name: "Your site" })).toBeVisible();
    // Also one is a list: whoever has it read to them hears that there are no more.
    expect(
      within(screen.getByRole("list", { name: "Sites" })).getAllByRole("listitem"),
    ).toHaveLength(1);
    expect(await title()).toHaveTextContent(/^Good /);
    expect(await screen.findByText("Your site is up.")).toBeVisible();
    expect(await screen.findByText("2,300")).toBeVisible();
    expect(
      screen.getByRole("img", { name: "Page views of the last 14 days, from 1,000 to 2,300" }),
    ).toBeVisible();
    // The site itself, locked in a frame, which nobody has to hear of twice.
    const picture = container.querySelector("iframe");
    expect(picture).toHaveAttribute("src", "/picture/s-shop");
    expect(picture).toHaveAttribute("sandbox", "");
    expect(picture).toHaveAttribute("aria-hidden", "true");
    expect(await screen.findByText("An update is there")).toBeVisible();
    // What has no limit has no bar, and nobody looks for processors here.
    expect(screen.getAllByRole("meter").map((m) => m.getAttribute("aria-valuetext"))).toEqual([
      "1 of 5",
    ]);
    expect(await screen.findByText("You updated shop")).toBeVisible();
    expect(screen.getByRole("link", { name: "Bring something back" })).toHaveAttribute(
      "href",
      "/panel/projects/a1/backups",
    );
    await expectAccessible();
  });

  it("goes into WordPress as whoever clicks, in a new tab", async () => {
    const tab = { opener: window, location: { href: "" }, close: vi.fn() };
    vi.spyOn(window, "open").mockReturnValue(tab as unknown as Window);
    const { asked } = home([site("shop"), site("blog")]);
    fireEvent.click(await screen.findByRole("button", { name: "Edit in WordPress: shop" }));
    await waitFor(() => expect(tab.location.href).toBe("https://shop.example/.innkeeper/login#T"));
    expect(asked).toContainEqual(["sign in", "s-shop", "anna"]);

    // A browser that blocks the tab gets a link.
    vi.spyOn(window, "open").mockReturnValue(null);
    fireEvent.click(screen.getByRole("button", { name: "Edit in WordPress: shop" }));
    expect(await screen.findByRole("link", { name: "sign in here" })).toHaveAttribute(
      "href",
      "https://shop.example/.innkeeper/login#T",
    );
  });

  it("waits for what the page asks already, and does not ask the server twice", async () => {
    const tab = { opener: window, location: { href: "" }, close: vi.fn() };
    vi.spyOn(window, "open").mockReturnValue(tab as unknown as Window);
    const { asked } = home([site("shop")]);
    fireEvent.click(await screen.findByRole("button", { name: "Edit in WordPress: shop" }));
    await waitFor(() => expect(tab.location.href).toBe("https://shop.example/.innkeeper/login#T"));
    expect(await screen.findByText("An update is there")).toBeVisible();
    expect(asked.filter((a) => (a as unknown[])[0] === "read")).toEqual([["read", "s-shop"]]);
    expect(tab.close).not.toHaveBeenCalled();
  });

  it("looks again who is in WordPress, if whoever was there has gone", async () => {
    const tab = { opener: window, location: { href: "" }, close: vi.fn() };
    vi.spyOn(window, "open").mockReturnValue(tab as unknown as Window);
    const { asked } = home([site("shop")]);
    expect(await screen.findByText("An update is there")).toBeVisible();
    gone.push("anna");
    fireEvent.click(await screen.findByRole("button", { name: "Edit in WordPress: shop" }));
    await waitFor(() => expect(tab.location.href).toBe("https://shop.example/.innkeeper/login#T"));
    expect(asked.filter((a) => (a as unknown[])[0] !== "lately")).toEqual([
      ["read", "s-shop"],
      ["sign in", "s-shop", "anna"],
      ["read", "s-shop"],
      ["sign in", "s-shop", "carl"],
    ]);
  });

  it("does not ask the server of several sites for their updates", async () => {
    home([site("shop"), site("blog", { wordpress: false })]);
    expect(await screen.findByText("Both of your sites are up.")).toBeVisible();
    expect(screen.queryByText(/An update is there/)).toBeNull();
    expect(screen.getByRole("link", { name: "All about it: blog" })).toHaveAttribute(
      "href",
      "/panel/projects/a1/sites/blog",
    );
  });

  it("has a list from seven on, without pictures, and what does not work on top", async () => {
    const names = ["ant", "bee", "cat", "dog", "eel", "fox", "gnu"];
    const { container } = home(
      names.map((n) => site(n, n === "fox" ? { picture: SitePicture.DOOR } : {})),
      ["fox"],
    );
    expect(await screen.findByRole("heading", { name: "Your seven sites" })).toBeVisible();
    await screen.findByText("Six of your sites are up and one does not work.");
    const list = screen.getByRole("list", { name: "Sites" });
    expect(
      within(list)
        .getAllByRole("heading")
        .map((h) => h.textContent),
    ).toEqual(["fox", ...names.filter((n) => n !== "fox")]);
    expect(within(list).getByText("Does not work")).toBeVisible();
    expect(within(list).getByRole("link", { name: "Look at it: fox" })).toHaveAttribute(
      "href",
      "/panel/projects/a1/sites/fox",
    );
    expect(container.querySelector("iframe")).toBeNull();
    await expectAccessible();
  });
});
