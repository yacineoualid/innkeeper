// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  type HappeningSchema,
  LatelyActor,
  LatelyKind,
  LatelyService,
  type ListLatelyRequest,
  SiteService,
  WayBack,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi, signedIn } from "../../test-utils.tsx";
import { LatelyPage } from "./Lately.tsx";

const noon = new Date();
noon.setHours(12, 0, 0, 0);
const at = (days: number, hours = 0) =>
  timestampFromDate(new Date(noon.getTime() - (days * 24 + hours) * 3_600_000));

const all: MessageInitShape<typeof HappeningSchema>[] = [
  {
    id: "1",
    at: at(0),
    actor: LatelyActor.YOU,
    what: "updated the plugin Contact Form 7 of the site journal",
    kind: LatelyKind.SITES,
    siteId: "s1",
    wayBack: WayBack.WORDPRESS,
  },
  {
    id: "2",
    at: at(1),
    since: at(1, 2),
    actor: LatelyActor.PERSON,
    name: "Bert Moor",
    what: "changed 4 files of the site shop",
    more: "All of them in themes/petal",
    kind: LatelyKind.FILES,
  },
  {
    id: "3",
    at: at(1, 3),
    actor: LatelyActor.HOST,
    name: "Nordlicht Hosting",
    what: "looked at this project",
    more: "Because of your question “It is slow”",
    kind: LatelyKind.PEOPLE,
  },
  {
    id: "4",
    at: at(20),
    actor: LatelyActor.YOU,
    what: "removed the site old-shop",
    kind: LatelyKind.SITES,
    wayBack: WayBack.SITE,
    goneSiteId: "gone",
    backUntil: at(-10),
  },
];

function page(canManage = true) {
  const asked: ListLatelyRequest[] = [];
  const back = vi.fn();
  const transport = createRouterTransport(({ service }) => {
    signedIn(service, { user: { name: "Anna Berg" } });
    service(LatelyService, {
      listLately: (r) => {
        asked.push(r);
        const some = all.filter((h) => !r.kind || h.kind === r.kind);
        return r.before
          ? { happenings: some.slice(3) }
          : { happenings: some.slice(0, 3), next: some.length > 3 ? "3" : "" };
      },
    });
    service(SiteService, {
      listSites: () => ({ sites: [{ id: "s1", name: "journal", projectId: "a1" }] }),
      putSiteBack: (r) => {
        back(r.siteId);
        return { leftOut: ["shop.example did not come back: another site has it now."] };
      },
    });
  });
  renderWithApi(
    <main>
      <LatelyPage projectId="a1" canManage={canManage} />
    </main>,
    transport,
  );
  return { asked, back };
}

it("says who did what, by day, with the way back", async () => {
  const { asked, back } = page();
  const today = await screen.findByRole("region", { name: "Today" });
  expect(today).toHaveTextContent("You updated the plugin Contact Form 7 of the site journal");
  expect(
    await within(today).findByRole("link", { name: "Have the old state back" }),
  ).toHaveAttribute("href", "/panel/projects/a1/sites/journal");
  const yesterday = screen.getByRole("region", { name: "Yesterday" });
  expect(within(yesterday).getAllByRole("listitem")[0]).toHaveTextContent(
    /Bert Moor changed 4 files of the site shopFrom \S+ (AM|PM) on, all of them in themes\/petal/,
  );
  expect(yesterday).toHaveTextContent("Because of your question “It is slow”");
  await expectAccessible();

  fireEvent.click(screen.getByRole("button", { name: "Show what was before that" }));
  fireEvent.click(await screen.findByRole("button", { name: "Bring it back" }));
  expect(await screen.findByText(/not all of it. shop.example did not come back/)).toBeVisible();
  expect(back).toHaveBeenCalledWith("gone");
  expect(asked.some((r) => r.before === "3")).toBe(true);
  expect(screen.queryByRole("button", { name: "Show what was before that" })).toBeNull();
});

it("shows only one kind, if somebody wants it", async () => {
  const { asked } = page();
  await screen.findByText(/looked at this project/);
  fireEvent.click(screen.getByRole("radio", { name: "Email" }));
  expect(await screen.findByText("There is nothing of that in the last 90 days.")).toBeVisible();
  expect(asked.at(-1)?.kind).toBe(LatelyKind.EMAIL);
});

it("has no way back for whoever may only look", async () => {
  page(false);
  await screen.findByText(/looked at this project/);
  await waitFor(() => expect(screen.queryByText("Loading…")).toBeNull());
  expect(screen.queryByRole("link", { name: "Have the old state back" })).toBeNull();
});
