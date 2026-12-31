// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type GetServerMetricsResponse, MonitorService, type ServerState } from "@innkeeper/api";
import { Badge, Card, LineChart, Meter, Notice } from "@innkeeper/ui";
import { keepPreviousData } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import { formatTime } from "../../lib/format.ts";
import {
  chartWindow,
  formatLoad,
  formatRate,
  formatShare,
  formatSize,
  formatSpeed,
  measuredEvery,
  moment,
  type RangeName,
  rangeOf,
  serviceName,
  shortOfFiles,
} from "../../lib/monitor.ts";
import { RangePicker } from "./RangePicker.tsx";

/** What a server does and has done (ADR-0029). */
export function ServerNumbers({ nodeId, cpus }: { nodeId: string; cpus: number }) {
  const [range, setRange] = useState<RangeName>("hour");
  const { data, error, isPending, isPlaceholderData } = useQuery(
    MonitorService.method.getServerMetrics,
    { nodeId, range: rangeOf(range) },
    { refetchInterval: measuredEvery, placeholderData: keepPreviousData },
  );
  return (
    <>
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && !data.latest && (
        <Notice tone="info">
          This server has not measured anything yet. The first numbers come two minutes after its
          agent started.
        </Notice>
      )}
      {data?.latest && <Now nodeId={nodeId} state={data.latest} />}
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

function Now({ nodeId, state }: { nodeId: string; state: ServerState }) {
  return (
    <div className="grid gap-4 lg:grid-cols-2">
      <Card title="Memory and disks" description={`As of ${formatTime(state.at)}.`}>
        <div className="flex flex-col gap-4">
          <Meter
            label="Memory"
            value={Number(state.memoryUsed)}
            max={Number(state.memoryTotal)}
            format={formatSize}
            warnAt={0.9}
          />
          {state.disks.map((d) =>
            shortOfFiles(d) ? (
              <Meter
                key={d.path}
                label={`Files on ${d.path}`}
                value={Number(d.filesUsed)}
                max={Number(d.files)}
                format={(n) => n.toLocaleString()}
                warnAt={0.85}
                dangerAt={0.9}
              />
            ) : (
              <Meter
                key={d.path}
                label={`Disk ${d.path}`}
                value={Number(d.usedBytes)}
                max={Number(d.sizeBytes)}
                format={formatSize}
                warnAt={0.85}
                dangerAt={0.9}
              />
            ),
          )}
          {state.disks.length > 0 && (
            <p className="flex flex-wrap gap-x-4 gap-y-1 text-sm">
              {state.disks.map((d) => (
                <Link
                  key={d.path}
                  to="/console/servers/$serverId/disk"
                  params={{ serverId: nodeId }}
                  search={{ path: d.path }}
                  className="underline underline-offset-4"
                >
                  How {d.path} fills up
                </Link>
              ))}
            </p>
          )}
        </div>
      </Card>
      <Card title="Services" description="What the projects on this server need.">
        {state.services.length === 0 ? (
          <p className="text-fg-muted">None is set up yet.</p>
        ) : (
          <ul aria-label="Services" className="flex flex-col gap-2">
            {state.services.map((s) => (
              <li key={s.service} className="flex items-center justify-between gap-3">
                <span>{serviceName(s.service)}</span>
                <Badge tone={s.running ? "success" : "danger"}>
                  {s.running ? "Running" : "Not running"}
                </Badge>
              </li>
            ))}
          </ul>
        )}
      </Card>
    </div>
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
  const kills = data.points.reduce((n, p) => n + p.memoryKills, 0);
  const disks = data.latest?.disks.map((d) => d.path).slice(0, 3) ?? [];
  const at = (value: (p: (typeof data.points)[number]) => (number | undefined)[]) =>
    data.points.map((p) => ({ at: moment(p.at), values: value(p) }));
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
      <div className="grid gap-x-8 gap-y-7 md:grid-cols-2">
        <LineChart
          title="Processors"
          series={[
            { name: "At work" },
            { name: "Waiting for a disk" },
            { name: "Taken by the host" },
          ]}
          points={at((p) => [p.cpu, p.cpuWaiting, p.cpuStolen])}
          format={formatShare}
          max={1}
          {...w}
        />
        <LineChart
          title="Load"
          series={[{ name: "Load" }]}
          points={at((p) => [p.load])}
          format={formatLoad}
          limit={cpus > 0 ? { name: "Processors", value: cpus } : undefined}
          {...w}
        />
        <LineChart
          title="Memory"
          series={[{ name: "In use" }, { name: "Swap" }]}
          points={at((p) => [Number(p.memoryUsed), Number(p.swapUsed)])}
          format={formatSize}
          max={Number(data.latest?.memoryTotal ?? 0n) || undefined}
          base={1024}
          {...w}
        />
        <LineChart
          title="Disks, how full"
          series={disks.map((name) => ({ name }))}
          points={at((p) => disks.map((path) => p.disks.find((d) => d.path === path)?.used))}
          format={formatShare}
          max={1}
          {...w}
        />
        <LineChart
          title="Requests a minute, to all sites"
          series={[{ name: "All" }, { name: "Failed" }]}
          points={at((p) => [p.requests, p.failedRequests])}
          format={formatRate}
          {...w}
        />
        <LineChart
          title="Network"
          series={[{ name: "Received" }, { name: "Sent" }]}
          points={at((p) => [Number(p.networkReceived), Number(p.networkSent)])}
          format={formatSpeed}
          base={1024}
          {...w}
        />
        <LineChart
          title="Disks, reading and writing"
          series={[{ name: "Read" }, { name: "Written" }]}
          points={at((p) => [Number(p.diskRead), Number(p.diskWritten)])}
          format={formatSpeed}
          base={1024}
          {...w}
        />
      </div>
    </div>
  );
}
