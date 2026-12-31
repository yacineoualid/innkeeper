// SPDX-License-Identifier: AGPL-3.0-only

import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  ForecastDiskResponseSchema,
  GetInstallationResponseSchema,
  ListNodesResponseSchema,
  MonitorService,
  NodeService,
  SetupService,
} from "@innkeeper/api";
import { screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi, signedIn } from "../test-utils.tsx";
import { DiskForecast, DiskSketch, daysWithout } from "./DiskForecast.tsx";

const day = 86_400_000;
const GB = 1024n ** 3n;
const start = Date.UTC(2026, 11, 16, 12);

const filling = (more: MessageInitShape<typeof ForecastDiskResponseSchema> = {}) =>
  create(ForecastDiskResponseSchema, {
    days: Array.from({ length: 15 }, (_, i) => ({
      at: timestampFromMs(start + i * day),
      usedBytes: BigInt(700 + i * 10) * GB,
    })),
    sizeBytes: 960n * GB,
    usedBytes: 840n * GB,
    bytesEachDay: 10n * GB,
    fullAt: timestampFromMs(start + 26 * day),
    projects: [
      {
        accountId: "p1",
        project: "harbour",
        customerId: "c1",
        customerName: "Harbour Books",
        usedBytes: 186n * GB,
        limitBytes: 200n * GB,
        grewBytes: 70n * GB,
      },
    ],
    ...more,
  });

function api(f = filling(), permissions = ["nodes.read", "support.answer", "settings.manage"]) {
  const forecastDisk = vi.fn(() => f);
  const transport = createRouterTransport(({ service }) => {
    signedIn(service, { role: "owner", permissions });
    service(MonitorService, { forecastDisk });
    service(NodeService, {
      listNodes: () => create(ListNodesResponseSchema, { nodes: [{ id: "n1", name: "fra-2" }] }),
    });
    service(SetupService, {
      getInstallation: () =>
        create(GetInstallationResponseSchema, { setupFinished: true, features: ["support"] }),
    });
  });
  return { transport, forecastDisk };
}

const helps = () =>
  within(screen.getByRole("heading", { name: /^What helps/ }).closest("section") as HTMLElement)
    .getAllByRole("listitem")
    .map((li) => li.textContent);

describe("DiskForecast", () => {
  it("says when it is full, what helps, and who fills it", async () => {
    const { transport } = api();
    renderWithApi(<DiskForecast nodeId="n1" path="/" />, transport);
    expect(
      await screen.findByRole("heading", { name: /^fra-2 will be full around .*11/, level: 1 }),
    ).toBeVisible();
    expect(screen.getByRole("img", { name: /from 73% to 88%, and full on/ })).toBeVisible();
    // Without the 5 GiB that it brings each day, the 120 that are left last twice as long.
    expect(await screen.findByRole("link", { name: "Write to them" })).toHaveAttribute(
      "href",
      "/console/support?to=c1&about=p1",
    );
    expect(helps()).toEqual([
      "12 daysmoreAsk Harbour Books what they keep in harbourIt is 70.0 GiB more than two weeks ago. It may have 14.0 GiB more.Write to them",
      expect.stringMatching(/^10 daysmoreHave a disk that is 100 GiB larger/),
    ]);
    const who = within(screen.getByRole("list", { name: "Who grew most in two weeks" }));
    expect(who.getByText("+ 70.0 GiB")).toBeVisible();
    expect(who.getByRole("link", { name: "harbour" })).toHaveAttribute(
      "href",
      "/panel/projects/p1/files",
    );
    await expectAccessible();
  });

  it("speaks of backups that are on the same disk", async () => {
    const { transport } = api(filling({ backupsBytes: 60n * GB }));
    renderWithApi(<DiskForecast nodeId="n1" path="/" />, transport);
    expect(await screen.findByRole("link", { name: "Choose a place" })).toBeVisible();
    expect(helps()[0]).toMatch(/^6 daysmoreKeep the backups somewhere elseThey take 60.0 GiB/);
  });

  it("offers nothing that somebody may not do", async () => {
    const { transport } = api(filling({ backupsBytes: 60n * GB }), ["nodes.read"]);
    renderWithApi(<DiskForecast nodeId="n1" path="/" />, transport);
    await screen.findByRole("heading", { level: 1 });
    expect(screen.queryByRole("link", { name: "Choose a place" })).toBeNull();
    expect(screen.queryByRole("link", { name: "Write to them" })).toBeNull();
    expect(screen.queryByRole("link", { name: "Look at it" })).toBeNull();
  });

  it("says so if it does not fill up", async () => {
    const quiet = filling({ bytesEachDay: 0n, fullAt: undefined, projects: [] });
    renderWithApi(<DiskForecast nodeId="n1" path="/srv" />, api(quiet).transport);
    expect(
      await screen.findByRole("heading", { name: "The disk /srv of fra-2", level: 1 }),
    ).toBeVisible();
    expect(screen.getByText(/^It will not be full within two weeks/)).toBeVisible();
    expect(screen.queryByText("more")).toBeNull();
  });

  it("knows how much longer it lasts without one that grows", () => {
    const f = filling();
    const [p] = f.projects;
    if (!p) throw new Error("nobody grows");
    expect(daysWithout(f, p)).toBe(12);
    expect(daysWithout(f, { ...p, grewBytes: 140n * GB })).toBe(Number.POSITIVE_INFINITY);
  });
});

describe("DiskSketch", () => {
  it("asks for the disk that the link leads to", async () => {
    const { transport, forecastDisk } = api();
    const { container } = renderWithApi(
      <DiskSketch link="/console/servers/n1/disk?path=%2Fsrv" />,
      transport,
    );
    await vi.waitFor(() => expect(container.querySelector("svg")).not.toBeNull());
    expect(forecastDisk).toHaveBeenCalledWith(
      expect.objectContaining({ nodeId: "n1", path: "/srv" }),
      expect.anything(),
    );
  });
});
