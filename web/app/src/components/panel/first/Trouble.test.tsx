// SPDX-License-Identifier: AGPL-3.0-only

import type { MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  AlertKind,
  BackupService,
  BackupState,
  type ExplainSiteResponseSchema,
  LatelyActor,
  LatelyService,
  MonitorService,
  type RestoreBackupRequest,
  SiteKind,
  SitePicture,
  SiteService,
  SiteState,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi, signedIn } from "../../test-utils.tsx";
import { SitePage } from "./SitePage.tsx";

// In the middle of a day: shortly after midnight, 40 minutes ago was yesterday. Only the clock, so that
// what waits, waits as always.
beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"], now: new Date("2026-12-31T12:00:00Z") });
});
afterEach(() => {
  vi.useRealTimers();
});

const ago = (minutes: number) => timestampFromDate(new Date(Date.now() - minutes * 60_000));
const file = "sites/shop/public/themes/petal/functions.php";

/** A shop that answers with an error since 40 minutes, with copies from before and after that. */
function broken(why: MessageInitShape<typeof ExplainSiteResponseSchema> = {}, canManage = true) {
  const restored: RestoreBackupRequest[] = [];
  const transport = createRouterTransport(({ service }) => {
    signedIn(service, { user: { name: "Anna Berg" } });
    service(SiteService, {
      listSites: () => ({
        sites: [
          {
            id: "s1",
            name: "shop",
            projectId: "a1",
            kind: SiteKind.PHP,
            phpVersion: "8.4",
            state: SiteState.READY,
            documentRoot: "/home/anna/sites/shop/public",
            previewDomain: "shop.203-0-113-10.sslip.io",
            picture: SitePicture.DOOR,
          },
        ],
      }),
      getSiteRules: () => ({ rules: {} }),
      explainSite: () => ({ problem: "it answered 500 (Internal Server Error)", ...why }),
    });
    service(MonitorService, {
      listSiteTraffic: () => ({
        sites: [
          {
            siteId: "s1",
            name: "shop",
            watched: true,
            health: { problem: why.problem ?? "it answered 500 (Internal Server Error)" },
          },
        ],
      }),
      listAlerts: () => ({
        alerts: [{ id: "x", kind: AlertKind.SITE, siteId: "s1", beganAt: ago(40) }],
      }),
    });
    service(BackupService, {
      listBackups: () => ({
        backups: [
          { id: "after", state: BackupState.SUCCEEDED, startedAt: ago(5) },
          { id: "before", state: BackupState.SUCCEEDED, startedAt: ago(9 * 24 * 60) },
        ],
      }),
      listBackupDatabases: () => ({
        databases: [
          { engine: "mariadb", name: "anna_shop", exists: true },
          { engine: "mariadb", name: "anna_journal", exists: true },
          { engine: "mariadb", name: "anna_gone" },
        ],
      }),
      restoreBackup: (r) => {
        restored.push(r);
        return {};
      },
    });
    service(LatelyService, {
      listLately: () => ({
        happenings: [
          {
            id: "1",
            at: ago(43),
            actor: LatelyActor.PERSON,
            name: "Bert Moor",
            brief: "changed functions.php",
            paths: [file],
          },
          { id: "2", at: ago(500), actor: LatelyActor.YOU, brief: "added a mailbox" },
        ],
      }),
    });
  });
  renderWithApi(
    <main>
      <SitePage projectId="a1" name="shop" canManage={canManage} />
    </main>,
    transport,
  );
  return restored;
}

it("says since when, what visitors see, and what was done shortly before", async () => {
  broken({
    says: 'PHP Parse error: syntax error, unexpected token "<b>"',
    file,
    line: 41,
    since: ago(40),
  });
  const lamp = await screen.findByRole("region", { name: "Needs you" });
  await within(lamp).findByRole("heading", { name: /^It answers with an error since \d/ });
  expect(lamp).toHaveTextContent("Your visitors see “Internal Server Error”.");
  expect(await within(lamp).findByText("Bert Moor changed functions.php")).toBeVisible();
  // That was hours before.
  expect(within(lamp).queryByText(/added a mailbox/)).toBeNull();

  const says = (await screen.findByRole("heading", { name: "What it says" })).closest(
    "section",
  ) as HTMLElement;
  expect(says).toHaveTextContent(/^What it saysIt comes from functions\.php, the file that Bert/);
  // What a site writes stays text.
  expect(says).toHaveTextContent('unexpected token "<b>"');
  expect(says).toHaveTextContent(`${file}, line 41`);
  expect(within(says).getByRole("link", { name: "Read the log" })).toHaveAttribute(
    "href",
    "/panel/projects/a1/sites/shop/logs",
  );
  await expectAccessible();
});

it("goes back to the last copy from before, and says first what is lost", async () => {
  const restored = broken();
  const lamp = await screen.findByRole("region", { name: "Needs you" });
  expect(await within(lamp).findByText(/such as orders, would be gone/)).toBeVisible();
  fireEvent.click(within(lamp).getByRole("button", { name: /^Go back to / }));
  const dialog = await screen.findByRole("dialog", { name: "Take shop back to an earlier day?" });
  expect(dialog).toHaveTextContent("such as orders, comments and changed pages, is gone from it");
  // Its own database is chosen by its name. One that is no longer there cannot come back so.
  const own = await within(dialog).findByRole("checkbox", { name: "anna_shop" });
  expect(own).toBeChecked();
  expect(within(dialog).getByRole("checkbox", { name: "anna_journal" })).not.toBeChecked();
  expect(within(dialog).queryByRole("checkbox", { name: "anna_gone" })).toBeNull();
  expect(within(dialog).getByLabelText("To how it was")).toHaveValue("before");
  await expectAccessible(dialog);

  fireEvent.click(own);
  expect(dialog).toHaveTextContent("only the files go back");
  fireEvent.click(own);
  expect(restored).toHaveLength(0);
  fireEvent.click(within(dialog).getByRole("button", { name: "Go back" }));
  await waitFor(() => expect(restored).toHaveLength(1));
  expect(restored[0]).toMatchObject({ backupId: "before", inPlace: true });
  expect(restored[0]?.items.map((i) => i.item)).toMatchObject([
    { case: "file", value: "sites/shop" },
    { case: "database", value: { engine: "mariadb", name: "anna_shop" } },
  ]);
});

it("says what its server found when there is no answer at all", async () => {
  broken({ problem: "it did not answer within 10 seconds" });
  const lamp = await screen.findByRole("region", { name: "Needs you" });
  await within(lamp).findByRole("heading", { name: /^It does not work since \d/ });
  expect(lamp).toHaveTextContent(
    "Its server asked for its first page, and it did not answer within 10 seconds.",
  );
  expect(screen.queryByRole("heading", { name: "What it says" })).toBeNull();
});

it("offers no way back to whoever may only look", async () => {
  broken({}, false);
  const lamp = await screen.findByRole("region", { name: "Needs you" });
  await within(lamp).findByText(/There is a good copy/);
  expect(screen.queryByRole("button", { name: /^Go back/ })).toBeNull();
});
