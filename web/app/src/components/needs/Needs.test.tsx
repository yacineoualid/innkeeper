// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampDate, timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  BackupService,
  type GetCurrentUserResponseSchema,
  ListBackupProblemsResponseSchema,
  ListNeedsResponseSchema,
  NeedService,
  NeedUrgency,
  OpenNeedKind,
  type OpenNeedSchema,
  type PutNeedAwayRequest,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { Folder } from "lucide-react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { NavGroup } from "../../lib/nav.ts";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { Morning } from "./Morning.tsx";
import { NeedsPage } from "./NeedsPage.tsx";

type Waits = MessageInitShape<typeof OpenNeedSchema>;
const { NOW, TODAY, SOON } = NeedUrgency;
const minute = 60_000;
const ago = (ms: number) => timestampFromMs(Date.now() - ms);

const waits = (): Waits[] => [
  {
    id: "site",
    kind: OpenNeedKind.SITE,
    urgency: NOW,
    title: "lumen.example does not work",
    why: "It answered 500.",
    action: "Look at it",
    link: "/panel/projects/lumen/sites",
    since: ago(5 * minute),
  },
  {
    id: "tickets",
    kind: OpenNeedKind.TICKET,
    urgency: NOW,
    title: "3 customers wait for an answer",
    action: "Answer",
    link: "/console/support",
    count: 3,
  },
  {
    id: "bill",
    kind: OpenNeedKind.BILL,
    urgency: TODAY,
    title: "Studio Kern could not be billed",
    action: "Look at it",
    link: "/console/sales/renewals",
  },
  {
    id: "cards",
    kind: OpenNeedKind.CARD,
    urgency: SOON,
    title: "The card of Marsh runs out",
    action: "Look at it",
    link: "/console/customers/marsh?tab=cards",
    until: ago(-9 * 24 * 60 * minute),
  },
];

function api(
  needs: Waits[],
  {
    put = vi.fn(),
    me,
    projects = 0,
  }: {
    put?: (r: PutNeedAwayRequest) => void;
    me?: MessageInitShape<typeof GetCurrentUserResponseSchema>;
    projects?: number;
  } = {},
) {
  return createRouterTransport(({ service }) => {
    signedIn(
      service,
      me ?? { role: "owner", user: { name: "Jonas Falk" }, permissions: ["projects.read"] },
    );
    service(NeedService, {
      listNeeds: () =>
        create(ListNeedsResponseSchema, { needs: needs.map((n) => ({ count: 1, ...n })) }),
      putNeedAway: (r) => {
        put(r);
        const n = needs.find((x) => x.id === r.id);
        if (!n) throw new ConnectError("this does not wait for you any more", Code.NotFound);
        n.awayUntil = r.until;
        return {};
      },
      bringNeedBack: (r) => {
        const n = needs.find((x) => x.id === r.id);
        if (n) n.awayUntil = undefined;
        return {};
      },
    });
    service(BackupService, {
      listBackupProblems: () =>
        create(ListBackupProblemsResponseSchema, { hasPlace: true, projects }),
    });
  });
}

const groups: NavGroup[] = [
  {
    label: "Customers",
    entries: [
      {
        label: "Projects",
        icon: Folder,
        to: "/panel",
        also: ["/panel/projects"],
      },
      { label: "Customers", icon: Folder, to: "/console/customers" },
    ],
  },
  {
    label: "Money",
    entries: [{ label: "Bills", icon: Folder, to: "/console/sales/renewals" }],
  },
  { label: "Support", entries: [{ label: "Tickets", icon: Folder, to: "/console/support" }] },
];
const page = <NeedsPage groups={groups} home="/console" />;

const region = (name: string) => within(screen.getByRole("region", { name }));
const titles = (name: string) =>
  screen.queryByRole("list", { name })
    ? within(screen.getByRole("list", { name }))
        .getAllByRole("listitem")
        .map((li) => li.querySelector("p")?.textContent)
    : [];

afterEach(() => vi.unstubAllGlobals());

describe("NeedsPage", () => {
  it("has what is urgent, the rest of the day, and what is to come", async () => {
    renderWithApi(page, api(waits()));
    expect(await screen.findByRole("heading", { name: "What needs you", level: 1 })).toBeVisible();
    expect(screen.getByText("Four things wait, two of them now.")).toBeVisible();
    expect(region("What is urgent").getAllByRole("listitem")).toHaveLength(2);
    expect(titles("What waits today")).toEqual(["Studio Kern could not be billed"]);
    expect(titles("What is to come")).toEqual(["The card of Marsh runs out"]);
    expect(screen.getByText("In 9 days")).toBeVisible();
    // Several say "Look at it", and each is told apart.
    const look = screen.getByRole("link", { name: "Look at it: lumen.example does not work" });
    expect(look).toHaveAttribute("href", "/panel/projects/lumen/sites");
    expect(
      screen.getByRole("link", { name: "Look at it: The card of Marsh runs out" }),
    ).toHaveAttribute("href", "/console/customers/marsh?tab=cards");
    await expectAccessible();
  });

  it("sorts by the groups of the menu", async () => {
    renderWithApi(page, api(waits()));
    const kinds = await screen.findByRole("group", { name: "Of which kind" });
    expect(within(kinds).getAllByRole("radio")).toHaveLength(4);
    fireEvent.click(within(kinds).getByRole("radio", { name: /^Money/ }));
    expect(titles("What waits today")).toEqual(["Studio Kern could not be billed"]);
    expect(screen.queryByRole("region", { name: "What is urgent" })).toBeNull();
    expect(titles("What is to come")).toEqual([]);
    // How much waits in all is said as before.
    expect(screen.getByText("Four things wait, two of them now.")).toBeVisible();
  });

  it("puts something away, and brings it back", async () => {
    const put = vi.fn();
    renderWithApi(page, api(waits(), { put }));
    const later = await screen.findByRole("button", {
      name: "Remind me later: Studio Kern could not be billed",
    });
    fireEvent.keyDown(later, { key: "Enter" });
    expect(await screen.findByText("Only for you. Others still see it.")).toBeVisible();
    fireEvent.click(screen.getByRole("menuitem", { name: /^In a week/ }));
    const away = within(await screen.findByRole("region", { name: "You have put away" }));
    expect(away.getByText("Studio Kern could not be billed")).toBeVisible();
    expect(titles("What waits today")).toEqual([]);
    expect(screen.getByText("Three things wait, two of them now.")).toBeVisible();
    const until = timestampDate(put.mock.calls[0]?.[0].until);
    expect([until.getHours(), until.getMinutes()]).toEqual([8, 0]);

    fireEvent.click(away.getByRole("button", { name: /^Bring it back/ }));
    await waitFor(() =>
      expect(titles("What waits today")).toEqual(["Studio Kern could not be billed"]),
    );
    expect(screen.queryByRole("region", { name: "You have put away" })).toBeNull();
  });

  it("offers an hour for what is urgent, and says if it was settled meanwhile", async () => {
    const needs = waits();
    renderWithApi(page, api(needs));
    const later = await screen.findByRole("button", { name: /^Remind me later: lumen/ });
    fireEvent.keyDown(later, { key: "Enter" });
    const times = await screen.findAllByRole("menuitem");
    expect(times.map((t) => t.firstChild?.textContent)).toEqual(["In an hour"]);
    needs.shift();
    fireEvent.click(times[0] as HTMLElement);
    expect(await screen.findByText("This does not wait for you any more.")).toBeVisible();
    await waitFor(() => expect(screen.queryByText("lumen.example does not work")).toBeNull());
  });

  it("leads by the title on a phone, and asks in a sheet when to come back", async () => {
    vi.stubGlobal("matchMedia", () => ({
      matches: false,
      addEventListener: () => {},
      removeEventListener: () => {},
    }));
    const put = vi.fn();
    renderWithApi(page, api(waits(), { put }));
    const title = await screen.findByRole("link", { name: "Studio Kern could not be billed" });
    expect(title).toHaveAttribute("href", "/console/sales/renewals");
    expect(screen.queryByRole("link", { name: /^Look at it: Studio/ })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /^Remind me later: Studio/ }));
    const sheet = within(await screen.findByRole("dialog", { name: "When shall it come back?" }));
    fireEvent.click(sheet.getByRole("button", { name: /^Tomorrow morning/ }));
    await waitFor(() => expect(put).toHaveBeenCalledOnce());
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("says that nothing waits", async () => {
    renderWithApi(page, api([]));
    expect(await screen.findByText("Nothing needs you")).toBeVisible();
    expect(screen.queryByRole("group", { name: "Of which kind" })).toBeNull();
  });
});

describe("Morning", () => {
  const more = (n: number): Waits[] =>
    Array.from({ length: n }, (_, i) => ({
      id: `m${i}`,
      urgency: TODAY,
      title: `Thing ${i}`,
      action: "Look at it",
      link: "/console/jobs",
    }));

  it("greets, and shows the first three", async () => {
    renderWithApi(<Morning />, api([...waits(), ...more(2)]), "/console");
    expect(
      await screen.findByRole("heading", { name: /^Good \w+, Jonas$/, level: 1 }),
    ).toBeVisible();
    const here = within(await screen.findByRole("region", { name: "Needs you" }));
    expect(here.getAllByRole("listitem")).toHaveLength(3);
    expect(here.getByRole("link", { name: "Three more, of which none is urgent" })).toHaveAttribute(
      "href",
      "/console/needs",
    );
  });

  it("shows a fourth one, and does not only speak of it", async () => {
    renderWithApi(<Morning />, api(waits()), "/console");
    const here = within(await screen.findByRole("region", { name: "Needs you" }));
    expect(here.getAllByRole("listitem")).toHaveLength(4);
    expect(here.queryByRole("link", { name: /more/ })).toBeNull();
  });

  it("has no lamp if nothing waits, and a word about the night", async () => {
    const [first] = waits();
    renderWithApi(
      <Morning />,
      api([{ ...first, awayUntil: ago(-minute) }], { projects: 231 }),
      "/console",
    );
    expect(await screen.findByText("Nothing needs you")).toBeVisible();
    expect(await screen.findByText(/^231 projects are backed up every night/)).toBeVisible();
    expect(screen.getByRole("link", { name: "What you have put away" })).toHaveAttribute(
      "href",
      "/console/needs",
    );
    expect(document.querySelector(".bg-lamp")).toBeNull();
  });
});
