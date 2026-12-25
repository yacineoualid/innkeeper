// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import { AlertKind, ListAlertsResponseSchema, MonitorService } from "@innkeeper/api";
import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { AlertNotices, AlertsCard } from "./Alerts.tsx";

const at = (minute: number) => timestampFromDate(new Date(2026, 11, 24, 10, minute));

const alerts = create(ListAlertsResponseSchema, {
  alerts: [
    {
      id: "1",
      kind: AlertKind.SITE,
      summary: "The site blog.test does not work: it answered 500.",
      grave: true,
      beganAt: at(5),
      nodeId: "n1",
      server: "web-1",
      accountId: "p1",
      project: "shop",
    },
    {
      id: "2",
      kind: AlertKind.DISK,
      summary: "The disk / of web-2 is full to 91%.",
      beganAt: at(7),
      nodeId: "n2",
      server: "web-2",
    },
    {
      id: "3",
      kind: AlertKind.SERVICE,
      summary: "MariaDB does not run on web-1.",
      grave: true,
      beganAt: at(1),
      endedAt: at(2),
      nodeId: "n1",
      server: "web-1",
    },
  ],
});

const serve = (list = alerts, me?: Parameters<typeof signedIn>[1]) =>
  createRouterTransport(({ service }) => {
    signedIn(service, me);
    service(MonitorService, { listAlerts: () => list });
  });

const full = create(ListAlertsResponseSchema, {
  alerts: [
    {
      id: "4",
      kind: AlertKind.PROJECT,
      summary: "The project shop is full: it has used all of its disk space of 10 GiB.",
      grave: true,
      beganAt: at(5),
      nodeId: "n1",
      server: "web-1",
      accountId: "p1",
      project: "shop",
    },
  ],
});

describe("AlertsCard", () => {
  it("leads to the project that is full", async () => {
    renderWithApi(<AlertsCard />, serve(full));
    expect(await screen.findByRole("link", { name: "shop" })).toHaveAttribute(
      "href",
      "/panel/projects/p1",
    );
  });

  it("lists what is wrong, and what was", async () => {
    const { container } = renderWithApi(<AlertsCard />, serve());
    const list = await screen.findByRole("list", { name: "Alerts" });
    const items = within(list).getAllByRole("listitem");
    expect(items).toHaveLength(2);
    expect(items[0]).toHaveTextContent(/^shopSite downThe site blog\.test does not work.* Since /);
    expect(items[1]).toHaveTextContent(/^web-2Disk filling up/);
    expect(within(items[1] as HTMLElement).getByRole("link", { name: "web-2" })).toHaveAttribute(
      "href",
      "/console/servers/n2",
    );
    expect(screen.getByText("Over in the last 7 days: 1")).toBeVisible();
    await expectAccessible(container);
  });

  it("says when all is well", async () => {
    renderWithApi(<AlertsCard />, serve(create(ListAlertsResponseSchema)));
    expect(await screen.findByText("Nothing is wrong with the servers and sites.")).toBeVisible();
    expect(screen.queryByRole("list")).toBeNull();
  });
});

describe("AlertNotices", () => {
  it("says what helps a project that is full", async () => {
    renderWithApi(<AlertNotices accountId="p1" />, serve(full));
    expect(await screen.findByText(/^The project shop is full/)).toBeVisible();
    await waitFor(() =>
      expect(screen.getByText(/^Uploads, sign-ins and updates fail/)).toHaveTextContent(
        "Delete what is not needed, such as old logs, archives and copies in Files, or raise the project’s limit in the console",
      ),
    );
    expect(screen.getByRole("link", { name: "Files" })).toHaveAttribute(
      "href",
      "/panel/projects/p1/files",
    );
  });

  it("sends a customer to their host for more space", async () => {
    renderWithApi(<AlertNotices accountId="p1" />, serve(full, { customers: [{ name: "Annas" }] }));
    expect(await screen.findByText(/^Uploads, sign-ins/)).toHaveTextContent(
      "ask your host for more space",
    );
  });

  it("shows what is wrong on a server now", async () => {
    renderWithApi(<AlertNotices nodeId="n1" />, serve());
    expect(await screen.findByRole("alert")).toHaveTextContent(/blog\.test/);
    expect(screen.queryByText(/web-2/)).toBeNull();
    expect(screen.queryByText(/MariaDB/)).toBeNull();
  });

  it("asks for a project's own", async () => {
    const list = vi.fn((_: { accountId: string }) => create(ListAlertsResponseSchema));
    renderWithApi(
      <AlertNotices accountId="p1" />,
      createRouterTransport(({ service }) => {
        service(MonitorService, { listAlerts: list });
      }),
    );
    await waitFor(() => expect(list).toHaveBeenCalled());
    expect(list.mock.calls[0]?.[0].accountId).toBe("p1");
  });
});
