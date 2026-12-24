// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { type Limits, MonitorService } from "@innkeeper/api";
import { Card, LineChart, Notice } from "@innkeeper/ui";
import { keepPreviousData } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import {
  chartWindow,
  formatProcessors,
  formatSize,
  formatSpeed,
  measuredEvery,
  moment,
  type RangeName,
  rangeOf,
} from "../../lib/monitor.ts";
import { RangePicker } from "./RangePicker.tsx";

/** What a project's programs use of the server (ADR-0029). */
export function ProjectNumbers({
  projectId,
  limits,
}: {
  projectId: string;
  limits: Limits | undefined;
}) {
  const [range, setRange] = useState<RangeName>("hour");
  const { data, error, isPending, isPlaceholderData } = useQuery(
    MonitorService.method.getProjectMetrics,
    { accountId: projectId, range: rangeOf(range) },
    { refetchInterval: measuredEvery, placeholderData: keepPreviousData },
  );
  const w = chartWindow(data?.window);
  const at = (value: (p: NonNullable<typeof data>["points"][number]) => number[]) =>
    (data?.points ?? []).map((p) => ({ at: moment(p.at), values: value(p) }));
  return (
    <Card
      title="Use of the server"
      description="What the project’s own programs use, measured once a minute. The work of MariaDB and PostgreSQL is not in it, nor is the space that databases take."
      actions={<RangePicker value={range} onChange={setRange} />}
    >
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {isPending && <p className="text-fg-muted">Loading…</p>}
      {data && (
        <div
          className={`grid gap-x-8 gap-y-7 md:grid-cols-2 lg:grid-cols-3 ${isPlaceholderData ? "opacity-60" : ""}`}
          aria-busy={isPlaceholderData}
        >
          <LineChart
            title="Processors"
            series={[{ name: "In use" }]}
            points={at((p) => [p.cpus])}
            format={formatProcessors}
            limit={limits && { name: "Allowance", value: limits.cpuPercent / 100 }}
            {...w}
          />
          <LineChart
            title="Memory"
            series={[{ name: "In use" }]}
            points={at((p) => [Number(p.memoryBytes)])}
            format={formatSize}
            base={1024}
            limit={limits && { name: "Allowance", value: Number(limits.memoryBytes) }}
            {...w}
          />
          <LineChart
            title="Reading and writing"
            series={[{ name: "Read" }, { name: "Written" }]}
            points={at((p) => [Number(p.diskRead), Number(p.diskWritten)])}
            format={formatSpeed}
            base={1024}
            {...w}
          />
          {data.points.some((p) => p.diskUsed !== undefined) && (
            <LineChart
              title="Disk space"
              series={[{ name: "In use" }]}
              points={data.points
                .filter((p) => p.diskUsed !== undefined)
                .map((p) => ({ at: moment(p.at), values: [Number(p.diskUsed)] }))}
              format={formatSize}
              base={1024}
              limit={
                limits?.diskBytes
                  ? { name: "Allowance", value: Number(limits.diskBytes) }
                  : undefined
              }
              {...w}
            />
          )}
        </div>
      )}
    </Card>
  );
}
