// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  AlertKind,
  BackupService,
  BackupState,
  BesideService,
  DeskService,
  LatelyService,
  ListBackupsResponseSchema,
  MonitorService,
  type RestoreBackupRequest,
  RestoreState,
  SiteKind,
  SiteService,
  SiteState,
  TicketSchema,
  TicketState,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { deskWorker, expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { Found } from "./Found.tsx";

const today = (hour: number, minute = 0) => timestampFromDate(new Date(2026, 11, 30, hour, minute));
type Restores = MessageInitShape<typeof ListBackupsResponseSchema>["restores"];

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"], now: new Date(2026, 11, 30, 9, 11) });
});
afterEach(() => {
  vi.useRealTimers();
});

/** A customer with two projects, and a site in one of them that broke two minutes after an update. */
function show({
  permissions = [...deskWorker, "hosting.manage"],
  restores = [],
  broken = true,
  canAnswer = true,
}: {
  permissions?: string[];
  restores?: Restores;
  broken?: boolean;
  canAnswer?: boolean;
} = {}) {
  const calls = { restored: [] as RestoreBackupRequest[], notes: [] as string[], changed: 0 };
  const transport = createRouterTransport(({ service }) => {
    signedIn(service, { role: "owner", permissions });
    service(BesideService, {
      readBeside: () => ({
        projects: [
          { id: "p1", name: "cafe" },
          { id: "p2", name: "other" },
        ],
        troubles: broken
          ? [
              {
                projectId: "p1",
                project: "cafe",
                text: "lumen.example answers with an error (500).",
                beganAt: today(8, 31),
              },
            ]
          : [],
      }),
      readBesideJobs: () => ({}),
    });
    service(MonitorService, {
      listAlerts: () => ({
        alerts: broken ? [{ kind: AlertKind.SITE, siteId: "s1", beganAt: today(8, 31) }] : [],
      }),
    });
    service(SiteService, {
      listSites: () => ({
        sites: [
          {
            id: "s1",
            projectId: "p1",
            name: "website",
            kind: SiteKind.PHP,
            state: SiteState.READY,
            documentRoot: "/home/cafe/sites/website/public",
            domains: [{ name: "lumen.example", primary: true }],
          },
          { id: "s2", projectId: "p1", name: "fine" },
        ],
      }),
      explainSite: () => ({
        problem: "it answered 500 (Internal Server Error)",
        since: today(8, 31),
      }),
    });
    service(LatelyService, {
      listLately: () => ({
        happenings: [{ id: "h1", at: today(8, 29), brief: "updated Booking Calendar" }],
      }),
    });
    service(BackupService, {
      listBackups: () =>
        create(ListBackupsResponseSchema, {
          backups: [
            {
              id: "b2",
              state: BackupState.SUCCEEDED,
              startedAt: today(8, 50),
              endedAt: today(8, 51),
            },
            {
              id: "b1",
              state: BackupState.SUCCEEDED,
              startedAt: today(2, 14),
              endedAt: today(2, 15),
            },
          ],
          restores,
        }),
      listBackupDatabases: () => ({
        databases: [{ engine: "mariadb", name: "website", exists: true }],
      }),
      restoreBackup: (r) => {
        calls.restored.push(r);
        return {};
      },
    });
    service(DeskService, {
      noteTicket: (r) => {
        calls.notes.push(r.text);
        return {};
      },
    });
  });
  const view = renderWithApi(
    <Found
      ticket={create(TicketSchema, { id: "t1", state: TicketState.OPEN, projectId: "p1" })}
      canAnswer={canAnswer}
      onChange={async () => {
        calls.changed++;
      }}
    />,
    transport,
  );
  return { calls, ...view };
}

describe("what Innkeeper found", () => {
  it("is put right from the ticket, and noted there", async () => {
    const { calls } = show();
    const found = await screen.findByRole("region", { name: "Innkeeper found this" });
    expect(found).toHaveTextContent(
      /cafe: lumen\.example answers with an error \(500\)\. Since 0?8:31( AM)?\./,
    );
    expect(
      await within(found).findByText(/^Shortly before: 0?8:29( AM)? updated Booking/),
    ).toBeVisible();
    expect(within(found).getByRole("link", { name: "Look at lumen.example" })).toHaveAttribute(
      "href",
      "/panel/projects/p1/sites/website",
    );
    // The last one from before it broke, and not the newest.
    fireEvent.click(
      await within(found).findByRole("button", { name: "Put last night’s version back…" }),
    );
    const window = within(await screen.findByRole("dialog"));
    expect(window.getByText(/orders, comments and changed pages, is gone from it/)).toBeVisible();
    expect(window.getByText(/^Ask them first/)).toBeVisible();
    await expectAccessible();
    const go = window.getByRole("button", { name: "Go back" });
    await waitFor(() => expect(go).toBeEnabled());
    fireEvent.click(go);
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(calls.restored[0]).toMatchObject({ backupId: "b1", inPlace: true });
    expect(calls.restored[0]?.items.map((i) => i.item.case)).toEqual(["file", "database"]);
    expect(calls.notes).toEqual([
      expect.stringMatching(/^I put lumen\.example back to how it was last night, 0?2:14( AM)?\.$/),
    ]);
    expect(calls.changed).toBe(1);
  });

  it("is only to be read by those who may not put it back", async () => {
    show({ permissions: deskWorker });
    const found = await screen.findByRole("region", { name: "Innkeeper found this" });
    expect(await within(found).findByRole("link", { name: "Look at lumen.example" })).toBeVisible();
    await within(found).findByText(/^Shortly before/);
    expect(within(found).queryByRole("button")).toBeNull();
  });

  it("says how far it is once it was put back, and when all is well again", async () => {
    const restore = (state: RestoreState, problem = "", hour = 9) => [
      { id: "r", inPlace: true, state, problem, createdAt: today(hour, 5), backupAt: today(2, 14) },
    ];
    const put = async () => screen.findByRole("region", { name: "What was put back" });
    let view = show({ restores: restore(RestoreState.BACKING_UP) });
    expect(await put()).toHaveTextContent(/^It is being put back: backing up first/);
    view.unmount();
    view = show({ restores: restore(RestoreState.SUCCEEDED) });
    expect(await put()).toHaveTextContent(/^It is put back.*Innkeeper looks within a few minutes/);
    view.unmount();
    view = show({ restores: restore(RestoreState.SUCCEEDED), broken: false });
    expect(await put()).toHaveTextContent(/^It is put back, and nothing is wrong any more/);
    expect(screen.queryByRole("region", { name: "Innkeeper found this" })).toBeNull();
    await expectAccessible(view.container);
    view.unmount();
    view = show({ restores: restore(RestoreState.FAILED, "The disk is full.") });
    expect(await put()).toHaveTextContent(/^Not all could be put back.*The disk is full\./);
    view.unmount();
    // One from this night has nothing to do with the question.
    show({ restores: restore(RestoreState.SUCCEEDED, "", 3), broken: false });
    await screen.findByText("Nothing has failed in their projects in the last day.");
    expect(screen.queryByRole("region", { name: "What was put back" })).toBeNull();
  });
});
