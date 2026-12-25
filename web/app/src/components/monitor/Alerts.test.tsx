// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import { AlertKind, ListAlertsResponseSchema, MonitorService } from "@innkeeper/api";
import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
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

const serve = (list = alerts) =>
  createRouterTransport(({ service }) => {
    service(MonitorService, { listAlerts: () => list });
  });

describe("AlertsCard", () => {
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
