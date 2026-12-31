// SPDX-License-Identifier: AGPL-3.0-only

import { useQuery } from "@connectrpc/connect-query";
import { MonitorService, type SitePoint, type SiteTraffic } from "@innkeeper/api";
import { Card, LineChart, Notice } from "@innkeeper/ui";
import { keepPreviousData } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../../lib/errors.ts";
import {
  chartWindow,
  formatCached,
  formatFailed,
  formatMilliseconds,
  formatRate,
  formatShare,
  formatSpeed,
  formatTypical,
  measuredEvery,
  milliseconds,
  moment,
  type RangeName,
  rangeOf,
} from "../../lib/monitor.ts";
import { RangePicker } from "./RangePicker.tsx";

/** What the visitors of a site got (ADR-0029). */
export function SiteRequests({ projectId, siteId }: { projectId: string; siteId: string }) {
  const [range, setRange] = useState<RangeName>("day");
  const { data, error, isPlaceholderData } = useQuery(
    MonitorService.method.listSiteTraffic,
    { accountId: projectId, range: rangeOf(range) },
    { refetchInterval: measuredEvery, placeholderData: keepPreviousData },
  );
  const site = data?.sites.find((s) => s.siteId === siteId);
  return (
    <Card
      title="Requests"
      description="What the edge answered to its visitors. It counts, and keeps nothing about who they were. Every picture is a request of its own."
      actions={<RangePicker value={range} onChange={setRange} />}
    >
      {error && <Notice tone="danger">{errorMessage(error)}</Notice>}
      {site && (
        <div className="flex flex-col gap-6">
          <Totals site={site} fading={isPlaceholderData} />
          <SiteCharts site={site} range={range} />
        </div>
      )}
    </Card>
  );
}

function Totals({ site: s, fading }: { site: SiteTraffic; fading: boolean }) {
  const fact = (name: string, value: string, bad = false) => (
    <div key={name}>
      <dt className="text-fg-muted">{name}</dt>
      <dd className={`text-lg font-semibold tabular-nums ${bad ? "text-danger-fg" : ""}`}>
        {value}
      </dd>
    </div>
  );
  return (
    <dl
      aria-label="Together"
      className={`flex flex-wrap gap-x-10 gap-y-4 ${fading ? "opacity-60" : ""}`}
    >
      {fact("Requests", s.requests.toLocaleString())}
      {fact("Failed", formatFailed(s.failed, s.requests), s.failed > 0n)}
      {fact("Typical time", formatTypical(milliseconds(s.typicalTime)))}
      {s.fromCache > 0n && fact("From the cache", formatCached(s.fromCache, s.requests))}
    </dl>
  );
}

function SiteCharts({ site, range }: { site: SiteTraffic; range: RangeName }) {
  const { data, error, isPlaceholderData } = useQuery(
    MonitorService.method.getSiteTraffic,
    { siteId: site.siteId, range: rangeOf(range) },
    { refetchInterval: measuredEvery, placeholderData: keepPreviousData },
  );
  if (error) return <Notice tone="danger">{errorMessage(error)}</Notice>;
  if (!data) return <p className="text-fg-muted">Loading…</p>;
  const w = chartWindow(data.window);
  const cached = data.points.some((p) => p.fromCache > 0);
  const at = (value: (p: SitePoint) => (number | undefined)[]) =>
    data.points.map((p) => ({ at: moment(p.at), values: value(p) }));
  return (
    <section
      aria-label={`Requests to ${site.name}`}
      aria-busy={isPlaceholderData}
      className={`grid gap-x-8 gap-y-7 md:grid-cols-2 lg:grid-cols-3 ${isPlaceholderData ? "opacity-60" : ""}`}
    >
      <LineChart
        title={`${site.name}: requests a minute`}
        series={[{ name: "Answered" }, { name: "Not found or refused" }, { name: "Failed" }]}
        points={at((p) => [p.answered + p.redirected, p.refused, p.failed])}
        format={formatRate}
        {...w}
      />
      <LineChart
        title={`${site.name}: time until the answer`}
        series={[{ name: "Half of them within" }, { name: "95 in 100 within" }]}
        points={at((p) => [milliseconds(p.typicalTime), milliseconds(p.slowTime)])}
        format={formatMilliseconds}
        {...w}
      />
      <LineChart
        title={`${site.name}: sent`}
        series={[{ name: "Sent" }]}
        points={at((p) => [Number(p.sent)])}
        format={formatSpeed}
        base={1024}
        {...w}
      />
      {cached && (
        <LineChart
          title={`${site.name}: from the page cache`}
          series={[{ name: "Of all requests" }]}
          points={at((p) => {
            const all = p.answered + p.redirected + p.refused + p.failed;
            return [all > 0 ? p.fromCache / all : undefined];
          })}
          format={formatShare}
          {...w}
        />
      )}
    </section>
  );
}
