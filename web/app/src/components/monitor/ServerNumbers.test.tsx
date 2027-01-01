// SPDX-License-Identifier: AGPL-3.0-only

import { create } from "@bufbuild/protobuf";
import { durationFromMs, timestampFromMs } from "@bufbuild/protobuf/wkt";
import { createRouterTransport } from "@connectrpc/connect";
import {
  ForecastDiskResponseSchema,
  GetProjectMetricsResponseSchema,
  type GetServerMetricsRequest,
  GetServerMetricsResponseSchema,
  LimitsSchema,
  MonitorService,
  TimeRange,
} from "@innkeeper/api";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithApi } from "../test-utils.tsx";
import { ProjectNumbers } from "./ProjectNumbers.tsx";
import { ServerNumbers } from "./ServerNumbers.tsx";

const until = Date.UTC(2026, 11, 24, 12, 0);
const minute = 60_000;
const gib = 1024n ** 3n;
const window = {
  from: timestampFromMs(until - 60 * minute),
  until: timestampFromMs(until),
  step: durationFromMs(minute),
};

const numbers = create(GetServerMetricsResponseSchema, {
  window,
  points: [3, 2, 1].map((n) => ({
    at: timestampFromMs(until - n * minute),
    cpu: n / 10,
    load: n,
    memoryUsed: gib,
    networkSent: 2048n,
    memoryKills: n === 1 ? 2 : 0,
    disks: [{ path: "/", used: 0.95 }],
    requests: 30,
    failedRequests: 1,
  })),
  latest: {
    at: timestampFromMs(until),
    memoryUsed: gib,
    memoryTotal: 4n * gib,
    disks: [
      { path: "/", sizeBytes: 100n * gib, usedBytes: 95n * gib, files: 1000n, filesUsed: 10n },
      { path: "/srv", sizeBytes: 100n * gib, usedBytes: gib, files: 1000n, filesUsed: 500n },
    ],
  },
});

function serve(answer: (req: GetServerMetricsRequest) => typeof numbers, diskUsed?: bigint) {
  return createRouterTransport(({ service }) => {
    service(MonitorService, {
      getServerMetrics: answer,
      forecastDisk: (r) =>
        create(ForecastDiskResponseSchema, { bytesEachDay: r.path === "/" ? gib : 0n }),
      getProjectMetrics: () =>
        create(GetProjectMetricsResponseSchema, {
          window,
          points: [
            {
              at: timestampFromMs(until - minute),
              cpus: 0.25,
              memoryBytes: 300n * 1024n * 1024n,
              diskUsed,
            },
          ],
        }),
    });
  });
}

describe("ServerNumbers", () => {
  it("shows how the server is, and what it did", async () => {
    const { container } = renderWithApi(
      <ServerNumbers nodeId="n1" cpus={4} />,
      serve(() => numbers),
    );
    const disk = await screen.findByRole("region", { name: "Disk" });
    expect(disk).toHaveTextContent("95.0 of 100 GiB");
    // At this pace.
    await waitFor(() => expect(disk).toHaveTextContent("Full in about five days"));
    expect(within(disk).getByRole("link")).toHaveAttribute(
      "href",
      "/console/servers/n1/disk?path=%2F",
    );
    // This one runs out of files first.
    expect(screen.getByRole("region", { name: "Files on /srv" })).toHaveTextContent("500 of 1,000");
    expect(screen.getByRole("region", { name: "Processors" })).toHaveTextContent("20%Load 1, of 4");
    expect(screen.getByRole("region", { name: "Memory" })).toHaveTextContent(
      "1.0 of 4.0 GiBNothing is swapped",
    );
    expect(screen.getByRole("region", { name: "Requests" })).toHaveTextContent(
      "30 a minuteOne in 30 failed within the hour",
    );
    expect(screen.getByText(/2 programs were ended in this time/)).toBeVisible();
    for (const name of ["Processors", "Load", "Memory", "Disks, how full", "Network"]) {
      expect(screen.getByRole("figure", { name })).toBeVisible();
    }
    const moments = screen.getByRole("slider", { name: "Processors, moment by moment" });
    fireEvent.change(moments, { target: { value: "0" } });
    expect(moments.getAttribute("aria-valuetext")).toMatch(/At work 30%, Waits for disks 0%/);
    await expectAccessible(container);
  });

  it("asks for the time that is chosen", async () => {
    const answer = vi.fn((_: GetServerMetricsRequest) => numbers);
    renderWithApi(<ServerNumbers nodeId="n1" cpus={4} />, serve(answer));
    fireEvent.click(await screen.findByRole("radio", { name: "90 days" }));
    await waitFor(() => expect(answer).toHaveBeenCalledTimes(2));
    expect(answer.mock.calls.map(([req]) => req.range)).toEqual([
      TimeRange.HOUR,
      TimeRange.QUARTER,
    ]);
  });

  it("says when nothing was measured yet", async () => {
    renderWithApi(
      <ServerNumbers nodeId="n1" cpus={4} />,
      serve(() => create(GetServerMetricsResponseSchema, { window })),
    );
    expect(await screen.findByText(/has not measured anything yet/)).toBeVisible();
    expect(screen.queryByRole("figure")).toBeNull();
  });
});

describe("ProjectNumbers", () => {
  it("compares with the project's allowance", async () => {
    const limits = create(LimitsSchema, { cpuPercent: 150, memoryBytes: gib });
    const { container } = renderWithApi(
      <ProjectNumbers projectId="p1" limits={limits} />,
      serve(() => numbers),
    );
    const memory = await screen.findByRole("figure", { name: "Memory" });
    expect(memory).toHaveTextContent("Allowance: 1.0 GiB");
    expect(screen.getByRole("figure", { name: "Processors" })).toHaveTextContent("Allowance: 1.5");
    // Its server does not count what it has on the disk.
    expect(screen.queryByRole("figure", { name: "Disk space" })).toBeNull();
    const slider = within(memory).getByRole("slider");
    fireEvent.focus(slider);
    expect(slider.getAttribute("aria-valuetext")).toMatch(/In use 300 MiB$/);
    await expectAccessible(container);
  });

  it("shows the disk space where it is counted", async () => {
    const limits = create(LimitsSchema, {
      cpuPercent: 100,
      memoryBytes: gib,
      diskBytes: 10n * gib,
    });
    renderWithApi(
      <ProjectNumbers projectId="p1" limits={limits} />,
      serve(() => numbers, 3n * gib),
    );
    const disk = await screen.findByRole("figure", { name: "Disk space" });
    expect(disk).toHaveTextContent("Allowance: 10.0 GiB");
    const slider = within(disk).getByRole("slider");
    fireEvent.focus(slider);
    expect(slider.getAttribute("aria-valuetext")).toMatch(/In use 3.0 GiB$/);
  });
});
