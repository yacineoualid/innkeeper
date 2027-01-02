// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import {
  type Disk,
  type GetServerMetricsResponse,
  MonitorService,
  type ServerPoint,
  type ServerState,
  TimeRange,
} from "@innkeeper/api";
import { BigNumber, Card, LineChart, Notice } from "@innkeeper/ui";
import { keepPreviousData } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import {
  chartWindow,
  formatLoad,
  formatRate,
  formatShare,
  formatSize,
  formatSpeed,
  measuredEvery,
  moment,
  ofSize,
  type RangeName,
  rangeOf,
  shortOfFiles,
} from "../../lib/monitor.ts";
import { failedWords, lastsFor } from "../../lib/servers.ts";
import { RangePicker } from "./RangePicker.tsx";

/** What a server does now, and what it did (ADR-0029, ADR-0085). */
export function ServerNumbers({ nodeId, cpus }: { nodeId: string; cpus: number }) {
  const [range, setRange] = useState<RangeName>("hour");
  // What is now stays what it is, whatever time the curves are about.
  const now = useQuery(
    MonitorService.method.getServerMetrics,
    { nodeId, range: TimeRange.HOUR },
    { refetchInterval: measuredEvery },
  );
  const { data, isPlaceholderData } = useQuery(
    MonitorService.method.getServerMetrics,
    { nodeId, range: rangeOf(range) },
    { refetchInterval: measuredEvery, placeholderData: keepPreviousData },
  );
  return (
    <>
      {now.error && <Notice tone="danger">{errorMessage(now.error)}</Notice>}
      {now.isPending && <p className="text-fg-muted">Loading…</p>}
      {now.data && !now.data.latest && (
        <Notice tone="info">
          This server has not measured anything yet. The first numbers come two minutes after its
          agent started.
        </Notice>
      )}
      {now.data?.latest && (
        <Now nodeId={nodeId} state={now.data.latest} points={now.data.points} cpus={cpus} />
      )}
      {data?.latest && (
        <Card
          title="Over time"
          description="Measured once a minute. Minutes are kept for 2 days, and hours for 90."
          actions={<RangePicker value={range} onChange={setRange} />}
        >
          <Charts data={data} cpus={cpus} fading={isPlaceholderData} />
        </Card>
      )}
    </>
  );
}

const sum = (points: readonly ServerPoint[], of: (p: ServerPoint) => number) =>
  points.reduce((n, p) => n + of(p), 0);

function Now({
  nodeId,
  state,
  points,
  cpus,
}: {
  nodeId: string;
  state: ServerState;
  points: readonly ServerPoint[];
  cpus: number;
}) {
  // One minute says little of how busy a server is.
  const lately = points.slice(-10);
  const cpu = lately.length > 0 ? sum(lately, (p) => p.cpu) / lately.length : undefined;
  const last = points.at(-1);
  const memory = Number(state.memoryUsed) / Math.max(Number(state.memoryTotal), 1);
  return (
    <div className="grid grid-cols-2 gap-3 sm:gap-4 xl:grid-cols-4">
      <BigNumber label="Processors" value={cpu === undefined ? "–" : formatShare(cpu)} share={cpu}>
        {last && `Load ${formatLoad(last.load)}${cpus > 0 ? `, of ${cpus}` : ""}`}
      </BigNumber>
      <BigNumber
        label="Memory"
        value={ofSize(Number(state.memoryUsed), Number(state.memoryTotal))}
        share={memory}
      >
        {state.swapUsed > 0n
          ? `${formatSize(Number(state.swapUsed))} are swapped`
          : "Nothing is swapped"}
      </BigNumber>
      {state.disks.map((d) => (
        <DiskNow key={d.path} nodeId={nodeId} disk={d} />
      ))}
      {last && (
        <BigNumber label="Requests" value={`${formatRate(last.requests)} a minute`}>
          {failedWords(
            sum(points, (p) => p.requests),
            sum(points, (p) => p.failedRequests),
          )}{" "}
          within the hour
        </BigNumber>
      )}
    </div>
  );
}

function DiskNow({ nodeId, disk: d }: { nodeId: string; disk: Disk }) {
  const { data: f } = useQuery(
    MonitorService.method.forecastDisk,
    { nodeId, path: d.path },
    { retry: false, staleTime: 10 * 60_000 },
  );
  const files = shortOfFiles(d);
  const [used, size] = files
    ? [Number(d.filesUsed), Number(d.files)]
    : [Number(d.usedBytes), Number(d.sizeBytes)];
  const each = Number(f?.bytesEachDay ?? 0n);
  return (
    <BigNumber
      label={
        <Link
          to="/console/servers/$serverId/disk"
          params={{ serverId: nodeId }}
          search={{ path: d.path }}
          className="rounded-sm underline underline-offset-4 after:absolute after:inset-0 after:rounded-xl focus-visible:outline-none focus-visible:after:outline-2 focus-visible:after:outline-focus"
        >
          {files ? `Files on ${d.path}` : d.path === "/" ? "Disk" : `Disk ${d.path}`}
        </Link>
      }
      value={
        files ? `${used.toLocaleString("en")} of ${size.toLocaleString("en")}` : ofSize(used, size)
      }
      share={used / Math.max(size, 1)}
      nearly={0.85}
    >
      {files
        ? "No more files fit on it then, however small"
        : f &&
          (used >= size
            ? "It is full"
            : each === 0
              ? "It does not grow"
              : `Full ${lastsFor((size - used) / each)}`)}
    </BigNumber>
  );
}

function Charts({
  data,
  cpus,
  fading,
}: {
  data: GetServerMetricsResponse;
  cpus: number;
  fading: boolean;
}) {
  const w = chartWindow(data.window);
  const kills = sum(data.points, (p) => p.memoryKills);
  const disks = data.latest?.disks.map((d) => d.path).slice(0, 3) ?? [];
  const at = (value: (p: ServerPoint) => (number | undefined)[]) =>
    data.points.map((p) => ({ at: moment(p.at), values: value(p) }));
  const most = (of: (p: ServerPoint) => number, format: (n: number) => string) =>
    data.points.length > 0 && `up to ${format(Math.max(...data.points.map(of)))}`;
  return (
    <div className={fading ? "opacity-60" : undefined} aria-busy={fading}>
      {kills > 0 && (
        <div className="mb-4">
          <Notice tone="warning">
            {kills === 1 ? "One program was" : `${kills} programs were`} ended in this time because
            there was no memory left.
          </Notice>
        </div>
      )}
      <div className="grid gap-x-8 gap-y-7 md:grid-cols-2 xl:grid-cols-3">
        <LineChart
          title="Processors"
          aside={most((p) => p.cpu, formatShare)}
          series={[{ name: "At work" }, { name: "Waits for disks" }, { name: "Taken by host" }]}
          points={at((p) => [p.cpu, p.cpuWaiting, p.cpuStolen])}
          format={formatShare}
          max={1}
          {...w}
        />
        <LineChart
          title="Memory"
          aside={most((p) => Number(p.memoryUsed), formatSize)}
          series={[{ name: "In use" }, { name: "Swap" }]}
          points={at((p) => [Number(p.memoryUsed), Number(p.swapUsed)])}
          format={formatSize}
          max={Number(data.latest?.memoryTotal ?? 0n) || undefined}
          base={1024}
          {...w}
        />
        <LineChart
          title="Load"
          aside={most((p) => p.load, formatLoad)}
          series={[{ name: "Load" }]}
          points={at((p) => [p.load])}
          format={formatLoad}
          limit={cpus > 0 ? { name: "Processors", value: cpus } : undefined}
          {...w}
        />
        <LineChart
          title="Requests a minute, to all sites"
          aside={most((p) => p.requests, formatRate)}
          series={[{ name: "All" }, { name: "Failed" }]}
          points={at((p) => [p.requests, p.failedRequests])}
          format={formatRate}
          {...w}
        />
        <LineChart
          title="Network"
          aside={most((p) => Number(p.networkReceived + p.networkSent), formatSpeed)}
          series={[{ name: "Received" }, { name: "Sent" }]}
          points={at((p) => [Number(p.networkReceived), Number(p.networkSent)])}
          format={formatSpeed}
          base={1024}
          {...w}
        />
        <LineChart
          title="Disks, reading and writing"
          aside={most((p) => Number(p.diskRead + p.diskWritten), formatSpeed)}
          series={[{ name: "Read" }, { name: "Written" }]}
          points={at((p) => [Number(p.diskRead), Number(p.diskWritten)])}
          format={formatSpeed}
          base={1024}
          {...w}
        />
        {/* It changes over weeks, and needs the room. */}
        <div className="md:col-span-full">
          <LineChart
            title="Disks, how full"
            series={disks.map((name) => ({ name }))}
            points={at((p) => disks.map((path) => p.disks.find((d) => d.path === path)?.used))}
            format={formatShare}
            max={1}
            {...w}
          />
        </div>
      </div>
    </div>
  );
}
